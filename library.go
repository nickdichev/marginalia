package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Doc struct {
	ID    string    `json:"id"`
	Path  string    `json:"path"`
	Label string    `json:"label,omitempty"`
	Title string    `json:"title"`
	Mod   time.Time `json:"mod"`
	Size  int64     `json:"-"`
	Order int       `json:"-"`
}

type source struct {
	path  string
	label string
}

// Library is the set of served documents. Directories and list files are
// rescanned on every Scan, so new docs show up without a restart.
type Library struct {
	inputs []string

	mu     sync.RWMutex
	docs   []*Doc
	byID   map[string]*Doc
	byPath map[string]*Doc
}

var mdExt = regexp.MustCompile(`(?i)\.(md|markdown|mdx)$`)

// listLine matches "1. Imports: /abs/path.md", "- path.md", "Label path.md", ...
var listLine = regexp.MustCompile(`^\s*(?:[-*]|\d+[.)])?\s*(.*?)[:\s]*((?:~|\.{0,2}/|[\w.-]+/)?\S*\.(?:md|markdown|mdx))\s*$`)

func NewLibrary(inputs []string) (*Library, error) {
	l := &Library{byID: map[string]*Doc{}, byPath: map[string]*Doc{}}
	for _, in := range inputs {
		abs, err := filepath.Abs(expandHome(in))
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(abs); err != nil {
			return nil, err
		}
		l.inputs = append(l.inputs, abs)
	}
	l.Scan()
	return l, nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return p
}

func (l *Library) sources() []source {
	var out []source
	for _, in := range l.inputs {
		fi, err := os.Stat(in)
		if err != nil {
			continue
		}
		switch {
		case fi.IsDir():
			filepath.WalkDir(in, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				name := d.Name()
				if d.IsDir() && p != in && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "deps" || name == "_build") {
					return filepath.SkipDir
				}
				if !d.IsDir() && mdExt.MatchString(name) {
					out = append(out, source{path: p})
				}
				return nil
			})
		case mdExt.MatchString(in):
			out = append(out, source{path: in})
		default:
			out = append(out, readList(in)...)
		}
	}
	return out
}

func readList(file string) []source {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []source
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		m := listLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		p := expandHome(m[2])
		if !filepath.IsAbs(p) {
			p = filepath.Join(filepath.Dir(file), p)
		}
		out = append(out, source{path: filepath.Clean(p), label: strings.TrimSpace(m[1])})
	}
	return out
}

// Scan refreshes the doc set; it reports whether the set itself changed and
// which docs' contents changed.
func (l *Library) Scan() (setChanged bool, changed []string) {
	srcs := l.sources()
	l.mu.Lock()
	defer l.mu.Unlock()

	seen := map[string]bool{}
	used := map[string]bool{}
	for _, d := range l.byPath {
		used[d.ID] = true
	}
	var docs []*Doc
	for i, s := range srcs {
		if seen[s.path] {
			continue
		}
		fi, err := os.Stat(s.path)
		if err != nil || fi.IsDir() {
			continue
		}
		seen[s.path] = true
		d := l.byPath[s.path]
		if d == nil {
			d = &Doc{Path: s.path, ID: newID(s.path, used)}
			used[d.ID] = true
			setChanged = true
		} else if !d.Mod.Equal(fi.ModTime()) || d.Size != fi.Size() {
			changed = append(changed, d.ID)
		}
		if d.Title == "" || !d.Mod.Equal(fi.ModTime()) {
			d.Title = readTitle(s.path)
		}
		d.Mod, d.Size, d.Label, d.Order = fi.ModTime(), fi.Size(), s.label, i
		docs = append(docs, d)
	}
	if len(docs) != len(l.docs) {
		setChanged = true
	}
	l.docs = docs
	l.byID, l.byPath = map[string]*Doc{}, map[string]*Doc{}
	for _, d := range docs {
		l.byID[d.ID], l.byPath[d.Path] = d, d
	}
	return setChanged, changed
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func newID(path string, used map[string]bool) string {
	base := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(mdExt.ReplaceAllString(filepath.Base(path), "")), "-"), "-")
	if base == "" {
		base = "doc"
	}
	if !used[base] {
		return base
	}
	h := sha256.Sum256([]byte(path))
	return base + "-" + hex.EncodeToString(h[:3])
}

func (l *Library) Docs() []Doc {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Doc, len(l.docs))
	for i, d := range l.docs {
		out[i] = *d
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}

func (l *Library) Get(id string) (Doc, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	d, ok := l.byID[id]
	if !ok {
		return Doc{}, false
	}
	return *d, true
}

// Resolve finds a served doc by absolute path, or by a path suffix such as
// "docs/plans/foo.md" mentioned in another doc.
func (l *Library) Resolve(p string) (string, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if d, ok := l.byPath[filepath.Clean(p)]; ok {
		return d.ID, true
	}
	return "", false
}

func (l *Library) ResolveSuffix(suffix string) (string, bool) {
	suffix = "/" + strings.TrimLeft(filepath.Clean(suffix), "./")
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, d := range l.docs {
		if strings.HasSuffix(d.Path, suffix) {
			return d.ID, true
		}
	}
	return "", false
}

func readTitle(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return filepath.Base(path)
	}
	fm, body, _ := splitFrontmatter(b)
	for _, kv := range parseFrontmatter(fm) {
		if kv.Key == "title" && kv.Value != "" {
			return strings.Trim(kv.Value, `"'`)
		}
	}
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(line[2:])
		}
	}
	return filepath.Base(path)
}
