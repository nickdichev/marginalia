package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Server struct {
	lib    *Library
	store  *Store
	author string

	mu   sync.Mutex
	subs map[chan string]struct{}
}

func NewServer(lib *Library, store *Store, author string) *Server {
	return &Server{lib: lib, store: store, author: author, subs: map[chan string]struct{}{}}
}

func (s *Server) Handler() http.Handler {
	static, _ := fs.Sub(webFS, "web")
	chromaCSS := ChromaCSS()
	mux := http.NewServeMux()

	shell := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, static, "index.html")
	}
	mux.HandleFunc("GET /{$}", shell)
	mux.HandleFunc("GET /d/{id}", shell)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /chroma.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		fmt.Fprint(w, chromaCSS)
	})

	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]string{"name": s.authorOf(r)})
	})
	mux.HandleFunc("GET /api/docs", s.listDocs)
	mux.HandleFunc("GET /api/docs/{id}", s.getDoc)
	mux.HandleFunc("DELETE /api/docs", s.deleteDocs)
	mux.HandleFunc("GET /api/docs/{id}/raw", s.withDoc(func(w http.ResponseWriter, r *http.Request, d Doc) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		http.ServeFile(w, r, d.Path)
	}))
	mux.HandleFunc("GET /api/docs/{id}/comments.md", s.withDoc(func(w http.ResponseWriter, r *http.Request, d Doc) {
		dc, err := s.store.Load(d.Path)
		if err != nil {
			httpErr(w, err, 500)
			return
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		fmt.Fprint(w, ExportMarkdown(d, dc, r.URL.Query().Has("all")))
	}))
	mux.HandleFunc("GET /api/docs/{id}/threads", s.withDoc(func(w http.ResponseWriter, r *http.Request, d Doc) {
		dc, err := s.store.Load(d.Path)
		if err != nil {
			httpErr(w, err, 500)
			return
		}
		writeJSON(w, dc.Threads)
	}))
	mux.HandleFunc("POST /api/docs/{id}/threads", s.createThread)
	mux.HandleFunc("POST /api/docs/{id}/threads/{tid}/comments", s.reply)
	mux.HandleFunc("PATCH /api/docs/{id}/threads/{tid}", s.patchThread)
	mux.HandleFunc("DELETE /api/docs/{id}/threads/{tid}", s.deleteThread)
	mux.HandleFunc("DELETE /api/docs/{id}/threads/{tid}/comments/{cid}", s.deleteComment)
	mux.HandleFunc("GET /api/events", s.events)

	// Files next to a doc (images etc.), confined to the doc's directory.
	mux.HandleFunc("GET /f/{id}/{path...}", s.withDoc(func(w http.ResponseWriter, r *http.Request, d Doc) {
		dir := filepath.Dir(d.Path)
		p := filepath.Join(dir, filepath.FromSlash(r.PathValue("path")))
		if rel, err := filepath.Rel(dir, p); err != nil || strings.HasPrefix(rel, "..") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, p)
	}))
	return mux
}

func (s *Server) authorOf(r *http.Request) string {
	// Set by `tailscale serve` for tailnet users.
	if n := r.Header.Get("Tailscale-User-Name"); n != "" {
		return n
	}
	if n := r.Header.Get("Tailscale-User-Login"); n != "" {
		return n
	}
	if s.author != "" {
		return s.author
	}
	return "me"
}

func (s *Server) withDoc(h func(http.ResponseWriter, *http.Request, Doc)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d, ok := s.lib.Get(r.PathValue("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		h(w, r, d)
	}
}

type docSummary struct {
	Doc
	Open     int `json:"open"`
	Resolved int `json:"resolved"`
}

func (s *Server) listDocs(w http.ResponseWriter, r *http.Request) {
	var out []docSummary
	for _, d := range s.lib.Docs() {
		sum := docSummary{Doc: d}
		if dc, err := s.store.Load(d.Path); err == nil {
			for _, t := range dc.Threads {
				if t.Resolved {
					sum.Resolved++
				} else {
					sum.Open++
				}
			}
		}
		out = append(out, sum)
	}
	writeJSON(w, out)
}

func (s *Server) getDoc(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lib.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	src, err := os.ReadFile(d.Path)
	if err != nil {
		httpErr(w, err, 500)
		return
	}
	rendered, err := Render(d, s.lib, src)
	if err != nil {
		httpErr(w, err, 500)
		return
	}
	dc, err := s.store.Load(d.Path)
	if err != nil {
		httpErr(w, err, 500)
		return
	}
	writeJSON(w, struct {
		Doc
		Rendered
		Threads []*Thread `json:"threads"`
	}{d, rendered, dc.Threads})
}

func (s *Server) mutate(w http.ResponseWriter, r *http.Request, fn func(*DocComments, Doc) error) {
	d, ok := s.lib.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	dc, err := s.store.Update(d.Path, func(dc *DocComments) error { return fn(dc, d) })
	if errors.Is(err, errNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		httpErr(w, err, 400)
		return
	}
	s.broadcast("comments:" + d.ID)
	writeJSON(w, dc.Threads)
}

var errNotFound = errors.New("not found")

func (s *Server) createThread(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Line    int    `json:"line"`
		LineEnd int    `json:"lineEnd"`
		Quote   string `json:"quote"`
		Body    string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Body) == "" || in.Line < 1 {
		httpErr(w, errors.New("need line and body"), 400)
		return
	}
	now := time.Now()
	s.mutate(w, r, func(dc *DocComments, _ Doc) error {
		dc.Threads = append(dc.Threads, &Thread{
			ID: newToken(), Line: in.Line, LineEnd: max(in.LineEnd, in.Line), Quote: in.Quote, Created: now,
			Comments: []Comment{{ID: newToken(), Author: s.authorOf(r), Body: in.Body, Created: now}},
		})
		return nil
	})
}

func (s *Server) reply(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Body) == "" {
		httpErr(w, errors.New("need body"), 400)
		return
	}
	s.mutate(w, r, func(dc *DocComments, _ Doc) error {
		t := dc.Find(r.PathValue("tid"))
		if t == nil {
			return errNotFound
		}
		t.Comments = append(t.Comments, Comment{ID: newToken(), Author: s.authorOf(r), Body: in.Body, Created: time.Now()})
		return nil
	})
}

func (s *Server) patchThread(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Resolved *bool `json:"resolved"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpErr(w, err, 400)
		return
	}
	s.mutate(w, r, func(dc *DocComments, _ Doc) error {
		t := dc.Find(r.PathValue("tid"))
		if t == nil {
			return errNotFound
		}
		if in.Resolved != nil {
			t.Resolved = *in.Resolved
		}
		return nil
	})
}

// deleteDocs removes served docs from disk, along with their comments. Docs
// are named by library ID, so only files marginalia is serving can be removed.
// DELETE is never a simple cross-origin request, so browsers preflight it.
func (s *Server) deleteDocs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.IDs) == 0 {
		httpErr(w, errors.New("need ids"), 400)
		return
	}
	deleted, errs := []string{}, []string{}
	for _, id := range in.IDs {
		d, ok := s.lib.Get(id)
		if !ok {
			errs = append(errs, id+": not found")
			continue
		}
		if err := os.Remove(d.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, id+": "+err.Error())
			continue
		}
		if err := s.store.Delete(d.Path); err != nil {
			errs = append(errs, id+": comments: "+err.Error())
		}
		deleted = append(deleted, id)
	}
	if len(deleted) > 0 {
		s.lib.Scan()
		s.broadcast("docs")
	}
	if len(deleted) == 0 {
		httpErr(w, errors.New(strings.Join(errs, "; ")), 400)
		return
	}
	writeJSON(w, map[string][]string{"deleted": deleted, "errors": errs})
}

func (s *Server) deleteThread(w http.ResponseWriter, r *http.Request) {
	s.mutate(w, r, func(dc *DocComments, _ Doc) error {
		for i, t := range dc.Threads {
			if t.ID == r.PathValue("tid") {
				dc.Threads = append(dc.Threads[:i], dc.Threads[i+1:]...)
				return nil
			}
		}
		return errNotFound
	})
}

func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request) {
	s.mutate(w, r, func(dc *DocComments, _ Doc) error {
		t := dc.Find(r.PathValue("tid"))
		if t == nil {
			return errNotFound
		}
		for i, c := range t.Comments {
			if c.ID == r.PathValue("cid") {
				t.Comments = append(t.Comments[:i], t.Comments[i+1:]...)
				if len(t.Comments) == 0 {
					for j, tt := range dc.Threads {
						if tt == t {
							dc.Threads = append(dc.Threads[:j], dc.Threads[j+1:]...)
						}
					}
				}
				return nil
			}
		}
		return errNotFound
	})
}

// Watch polls the doc set for file changes and pushes them to browsers.
func (s *Server) Watch(ctx context.Context) {
	tick := time.NewTicker(700 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			setChanged, changed := s.lib.Scan()
			if setChanged || len(changed) > 0 {
				s.broadcast("docs")
			}
			for _, id := range changed {
				s.broadcast("doc:" + id)
			}
		}
	}
}

func (s *Server) broadcast(ev string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch := make(chan string, 16)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}()
	fmt.Fprint(w, ": hi\n\n")
	flusher.Flush()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", ev)
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
		}
		flusher.Flush()
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, err error, code int) {
	http.Error(w, err.Error(), code)
}
