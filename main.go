// marginalia serves a set of markdown documents as nicely rendered pages
// (Pele-rendered mermaid, highlighted code) with line-anchored comment
// threads, optionally exposed on the tailnet via `tailscale serve`.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

const usageText = `marginalia — read, render and comment on markdown docs

USAGE
  marginalia [serve] [flags] <path>...    serve docs (default command)
  marginalia comments [flags] <file.md>... print comment threads as markdown

A <path> may be a .md file, a directory (scanned recursively), or a text
file listing markdown paths one per line ("1. Label: /path/to/doc.md").

SERVE FLAGS
  --port N          local port (default 7717)
  --addr HOST       bind address (default 127.0.0.1)
  --tailscale       expose via 'tailscale serve' (default true; --tailscale=false to disable)
  --ts-port N       tailnet HTTPS port (default 8443)
  --author NAME     author name for local (non-tailnet) comments (default $USER)
  --data DIR        comment store (default $XDG_DATA_HOME/marginalia)

COMMENTS FLAGS
  --all             include resolved threads
  --data DIR        comment store
`

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 {
		switch args[0] {
		case "serve", "comments":
			cmd, args = args[0], args[1:]
		case "help", "-h", "--help":
			fmt.Print(usageText)
			return
		}
	}
	var err error
	switch cmd {
	case "serve":
		err = cmdServe(args)
	case "comments":
		err = cmdComments(args)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "marginalia:", err)
		os.Exit(1)
	}
}

func defaultDataDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "marginalia")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "marginalia")
}

// interleave lets flags appear after positional args (`marginalia docs/*.md --port 9000`).
func interleave(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	return pos, nil
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	fs.Usage = func() { fmt.Print(usageText) }
	port := fs.Int("port", 7717, "")
	addr := fs.String("addr", "127.0.0.1", "")
	useTS := fs.Bool("tailscale", true, "")
	tsPort := fs.Int("ts-port", 8443, "")
	author := fs.String("author", os.Getenv("USER"), "")
	dataDir := fs.String("data", defaultDataDir(), "")
	paths, err := interleave(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}

	lib, err := NewLibrary(paths)
	if err != nil {
		return err
	}
	if len(lib.Docs()) == 0 {
		return errors.New("no markdown documents found in the given paths")
	}
	store := NewStore(*dataDir)
	srv := NewServer(lib, store, *author)

	ln, err := net.Listen("tcp", net.JoinHostPort(*addr, fmt.Sprint(*port)))
	if err != nil {
		return err
	}
	localPort := ln.Addr().(*net.TCPAddr).Port
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go srv.Watch(ctx)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "marginalia:", err)
			cancel()
		}
	}()

	fmt.Printf("marginalia: %d docs\n", len(lib.Docs()))
	fmt.Printf("  local    http://%s:%d\n", *addr, localPort)

	stopTS := func() {}
	if *useTS {
		url, stop, err := StartTailscaleServe(*tsPort, localPort)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  tailnet  unavailable: %v\n", err)
		} else {
			stopTS = stop
			fmt.Printf("  tailnet  %s\n", url)
		}
	}
	fmt.Printf("  comments %s\n", store.dir)

	<-ctx.Done()
	fmt.Println("\nmarginalia: shutting down")
	stopTS()
	shutdownCtx, c := context.WithTimeout(context.Background(), 3*time.Second)
	defer c()
	return httpSrv.Shutdown(shutdownCtx)
}

func cmdComments(args []string) error {
	fs := flag.NewFlagSet("comments", flag.ExitOnError)
	fs.Usage = func() { fmt.Print(usageText) }
	all := fs.Bool("all", false, "")
	dataDir := fs.String("data", defaultDataDir(), "")
	paths, err := interleave(fs, args)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("comments: give at least one markdown file")
	}
	lib, err := NewLibrary(paths)
	if err != nil {
		return err
	}
	store := NewStore(*dataDir)
	var out []string
	for _, d := range lib.Docs() {
		dc, err := store.Load(d.Path)
		if err != nil {
			return err
		}
		if md := ExportMarkdown(d, dc, *all); md != "" {
			out = append(out, md)
		}
	}
	if len(out) == 0 {
		fmt.Fprintln(os.Stderr, "no comments")
		return nil
	}
	fmt.Print(strings.Join(out, "\n---\n\n"))
	return nil
}
