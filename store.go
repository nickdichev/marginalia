package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Comment struct {
	ID      string    `json:"id"`
	Author  string    `json:"author"`
	Body    string    `json:"body"`
	Created time.Time `json:"created"`
}

type Thread struct {
	ID       string    `json:"id"`
	Line     int       `json:"line"`
	LineEnd  int       `json:"lineEnd"`
	Quote    string    `json:"quote,omitempty"`
	Resolved bool      `json:"resolved"`
	Created  time.Time `json:"created"`
	Comments []Comment `json:"comments"`
}

type DocComments struct {
	Path    string    `json:"path"`
	Threads []*Thread `json:"threads"`
}

func (dc *DocComments) Find(id string) *Thread {
	for _, t := range dc.Threads {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// Store keeps one JSON file per document, keyed by its absolute path, outside
// the document's repo so commenting never dirties a checkout.
type Store struct {
	dir string
	mu  sync.Mutex
}

func NewStore(dir string) *Store { return &Store{dir: dir} }

func (s *Store) file(path string) string {
	h := sha256.Sum256([]byte(path))
	return filepath.Join(s.dir, "comments", hex.EncodeToString(h[:8])+".json")
}

func (s *Store) Load(path string) (*DocComments, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(path)
}

func (s *Store) load(path string) (*DocComments, error) {
	dc := &DocComments{Path: path, Threads: []*Thread{}}
	b, err := os.ReadFile(s.file(path))
	if errors.Is(err, os.ErrNotExist) {
		return dc, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, dc); err != nil {
		return nil, err
	}
	return dc, nil
}

func (s *Store) Update(path string, fn func(*DocComments) error) (*DocComments, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dc, err := s.load(path)
	if err != nil {
		return nil, err
	}
	if err := fn(dc); err != nil {
		return nil, err
	}
	sort.SliceStable(dc.Threads, func(i, j int) bool { return dc.Threads[i].Line < dc.Threads[j].Line })
	b, err := json.MarshalIndent(dc, "", "  ")
	if err != nil {
		return nil, err
	}
	f := s.file(path)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return nil, err
	}
	tmp := f + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return nil, err
	}
	return dc, os.Rename(tmp, f)
}

// Delete drops a doc's comment file.
func (s *Store) Delete(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.file(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func newToken() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ExportMarkdown renders threads as path:line references with the quoted or
// source context, ready to paste into an agent prompt.
func ExportMarkdown(d Doc, dc *DocComments, includeResolved bool) string {
	src, _ := os.ReadFile(d.Path)
	lines := strings.Split(string(src), "\n")
	var b strings.Builder
	n := 0
	for _, t := range dc.Threads {
		if t.Resolved && !includeResolved {
			continue
		}
		n++
		loc := fmt.Sprintf("%s:%d", d.Path, t.Line)
		if t.LineEnd > t.Line {
			loc += fmt.Sprintf("-%d", t.LineEnd)
		}
		status := ""
		if t.Resolved {
			status = " (resolved)"
		}
		fmt.Fprintf(&b, "## `%s`%s\n\n", loc, status)
		quote := t.Quote
		if quote == "" && t.Line >= 1 && t.Line <= len(lines) {
			end := min(max(t.LineEnd, t.Line), len(lines), t.Line+3)
			quote = strings.Join(lines[t.Line-1:end], "\n")
		}
		if q := strings.TrimSpace(quote); q != "" {
			for _, l := range strings.Split(q, "\n") {
				fmt.Fprintf(&b, "> %s\n", l)
			}
			b.WriteString("\n")
		}
		for i, c := range t.Comments {
			indent := ""
			if i > 0 {
				indent = "  "
			}
			body := strings.ReplaceAll(strings.TrimSpace(c.Body), "\n", "\n"+indent+"  ")
			fmt.Fprintf(&b, "%s- **%s**: %s\n", indent, c.Author, body)
		}
		b.WriteString("\n")
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("# Comments: %s\n\n%d thread(s) on `%s`\n\n", d.Title, n, d.Path) + b.String()
}
