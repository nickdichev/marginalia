package main

import (
	"bytes"
	"fmt"
	"html"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/alecthomas/chroma/v2"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type KV struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type TOCEntry struct {
	Level int    `json:"level"`
	ID    string `json:"id"`
	Text  string `json:"text"`
}

type Rendered struct {
	HTML        string     `json:"html"`
	TOC         []TOCEntry `json:"toc"`
	Frontmatter []KV       `json:"frontmatter"`
	Lines       int        `json:"lines"`
}

// renderCtx carries per-document state into the shared goldmark pipeline.
type renderCtx struct {
	doc        Doc
	lib        *Library
	lineStarts []int
	lineOffset int
}

var renderCtxKey = parser.NewContextKey()

var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM, extension.Footnote, extension.DefinitionList),
	goldmark.WithParserOptions(
		parser.WithAutoHeadingID(),
		parser.WithASTTransformers(util.Prioritized(&lineTransformer{}, 100)),
	),
	goldmark.WithRendererOptions(
		renderer.WithNodeRenderers(util.Prioritized(&codeRenderer{}, 100)),
	),
)

func splitFrontmatter(src []byte) (fm, body []byte, offsetLines int) {
	s := string(src)
	if !strings.HasPrefix(s, "---\n") && !strings.HasPrefix(s, "---\r\n") {
		return nil, src, 0
	}
	rest := s[strings.Index(s, "\n")+1:]
	end := regexp.MustCompile(`(?m)^---\s*$`).FindStringIndex(rest)
	if end == nil {
		return nil, src, 0
	}
	consumed := len(s) - len(rest) + end[1]
	if consumed < len(s) && s[consumed] == '\n' {
		consumed++
	}
	return []byte(rest[:end[0]]), src[consumed:], strings.Count(s[:consumed], "\n")
}

// parseFrontmatter is a deliberately tiny YAML reader: top-level keys only,
// with nested/continuation lines folded into the previous value.
func parseFrontmatter(fm []byte) []KV {
	var out []KV
	for _, line := range strings.Split(string(fm), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' && line[0] != '-' {
			if k, v, ok := strings.Cut(line, ":"); ok {
				out = append(out, KV{Key: strings.TrimSpace(k), Value: strings.TrimSpace(v)})
				continue
			}
		}
		if len(out) > 0 {
			sep := "\n"
			if out[len(out)-1].Value == "" {
				sep = ""
			}
			out[len(out)-1].Value += sep + strings.TrimSpace(line)
		}
	}
	return out
}

func Render(doc Doc, lib *Library, src []byte) (Rendered, error) {
	fm, body, offset := splitFrontmatter(src)
	starts := []int{0}
	for i, b := range body {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	pc := parser.NewContext()
	pc.Set(renderCtxKey, &renderCtx{doc: doc, lib: lib, lineStarts: starts, lineOffset: offset})
	root := md.Parser().Parse(text.NewReader(body), parser.WithContext(pc))

	var toc []TOCEntry
	ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if h, ok := n.(*ast.Heading); ok && entering {
			id, _ := h.AttributeString("id")
			idb, _ := id.([]byte)
			toc = append(toc, TOCEntry{Level: h.Level, ID: string(idb), Text: plainText(h, body)})
		}
		return ast.WalkContinue, nil
	})

	var buf bytes.Buffer
	if err := md.Renderer().Render(&buf, body, root); err != nil {
		return Rendered{}, err
	}
	return Rendered{
		HTML:        buf.String(),
		TOC:         toc,
		Frontmatter: parseFrontmatter(fm),
		Lines:       bytes.Count(src, []byte("\n")) + 1,
	}, nil
}

func plainText(n ast.Node, src []byte) string {
	var b strings.Builder
	ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := c.(type) {
		case *ast.Text:
			b.Write(t.Segment.Value(src))
		case *ast.String:
			b.Write(t.Value)
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

// lineTransformer tags every block with its source line span (data-line /
// data-line-end, 1-based, in the original file including frontmatter), and
// rewrites links between served docs.
type lineTransformer struct{}

func (t *lineTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	rc, _ := pc.Get(renderCtxKey).(*renderCtx)
	if rc == nil {
		return
	}
	src := reader.Source()
	lineOf := func(off int) int { return sort.SearchInts(rc.lineStarts, off+1) + rc.lineOffset }

	var codeLinks []*ast.CodeSpan
	ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.Link:
			v.Destination = []byte(rc.rewrite(string(v.Destination), false))
		case *ast.Image:
			v.Destination = []byte(rc.rewrite(string(v.Destination), true))
		case *ast.CodeSpan:
			if _, isLink := v.Parent().(*ast.Link); !isLink && mdExt.MatchString(strings.TrimSpace(plainText(v, src))) {
				codeLinks = append(codeLinks, v)
			}
		}
		if n.Type() != ast.TypeBlock || n.Kind() == ast.KindDocument {
			return ast.WalkContinue, nil
		}
		if lo, hi, ok := span(n, src); ok {
			n.SetAttributeString("data-line", []byte(strconv.Itoa(lineOf(lo))))
			n.SetAttributeString("data-line-end", []byte(strconv.Itoa(lineOf(hi))))
		}
		return ast.WalkContinue, nil
	})

	// `docs/plans/foo.md` mentioned as code becomes a link when foo.md is served.
	for _, cs := range codeLinks {
		ref := strings.TrimSpace(plainText(cs, src))
		id, ok := rc.lib.Resolve(rc.abs(ref))
		if !ok {
			id, ok = rc.lib.ResolveSuffix(ref)
		}
		if !ok || id == rc.doc.ID {
			continue
		}
		link := ast.NewLink()
		link.Destination = []byte("/d/" + id)
		parent := cs.Parent()
		parent.ReplaceChild(parent, cs, link)
		link.AppendChild(link, cs)
	}
}

func (rc *renderCtx) abs(p string) string {
	p = expandHome(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(filepath.Dir(rc.doc.Path), p)
	}
	return filepath.Clean(p)
}

func (rc *renderCtx) rewrite(dest string, image bool) string {
	if dest == "" || strings.HasPrefix(dest, "#") || strings.Contains(dest, "://") || strings.HasPrefix(dest, "mailto:") || strings.HasPrefix(dest, "data:") {
		return dest
	}
	path, frag, _ := strings.Cut(dest, "#")
	if unesc, err := url.PathUnescape(path); err == nil {
		path = unesc
	}
	abs := rc.abs(path)
	if !image {
		if id, ok := rc.lib.Resolve(abs); ok {
			if frag != "" {
				return "/d/" + id + "#" + frag
			}
			return "/d/" + id
		}
	}
	rel, err := filepath.Rel(filepath.Dir(rc.doc.Path), abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return dest
	}
	return "/f/" + rc.doc.ID + "/" + (&url.URL{Path: filepath.ToSlash(rel)}).EscapedPath()
}

func span(n ast.Node, src []byte) (lo, hi int, ok bool) {
	lo, hi = -1, -1
	add := func(start, stop int) {
		if lo < 0 || start < lo {
			lo = start
		}
		if stop-1 > hi {
			hi = stop - 1
		}
	}
	ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if c.Type() == ast.TypeBlock {
			lines := c.Lines()
			for i := 0; i < lines.Len(); i++ {
				seg := lines.At(i)
				add(seg.Start, seg.Stop)
			}
			if fc, isFenced := c.(*ast.FencedCodeBlock); isFenced && fc.Info != nil {
				add(fc.Info.Segment.Start, fc.Info.Segment.Stop)
			}
		} else if t, isText := c.(*ast.Text); isText {
			add(t.Segment.Start, t.Segment.Stop)
		}
		return ast.WalkContinue, nil
	})
	if hi < lo {
		hi = lo
	}
	return lo, hi, lo >= 0
}

// codeRenderer highlights code with chroma and leaves mermaid source for
// Pele to render in the browser.
type codeRenderer struct{}

var codeFormatter = chromahtml.New(chromahtml.WithClasses(true))

func (r *codeRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindFencedCodeBlock, r.render)
	reg.Register(ast.KindCodeBlock, r.render)
}

func lineAttrs(n ast.Node) string {
	var b strings.Builder
	for _, k := range []string{"data-line", "data-line-end"} {
		if v, ok := n.AttributeString(k); ok {
			fmt.Fprintf(&b, ` %s="%s"`, k, v)
		}
	}
	return b.String()
}

func (r *codeRenderer) render(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	lang := ""
	if fc, ok := n.(*ast.FencedCodeBlock); ok && fc.Info != nil {
		if f := strings.Fields(string(fc.Info.Segment.Value(src))); len(f) > 0 {
			lang = strings.ToLower(f[0])
		}
	}
	var code strings.Builder
	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		code.Write(seg.Value(src))
	}

	if lang == "mermaid" {
		fmt.Fprintf(w, `<div class="mermaid-block"%s><pre class="mermaid-src">%s</pre></div>`+"\n", lineAttrs(n), html.EscapeString(code.String()))
		return ast.WalkSkipChildren, nil
	}

	lexer := lexers.Get(lang)
	if lexer == nil && lang == "" {
		lexer = lexers.Analyse(code.String())
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	it, err := chroma.Coalesce(lexer).Tokenise(nil, code.String())
	if err != nil {
		return ast.WalkStop, err
	}
	fmt.Fprintf(w, `<div class="code-block" data-lang="%s"%s>`, html.EscapeString(lang), lineAttrs(n))
	if err := codeFormatter.Format(w, styles.Get("github"), it); err != nil {
		return ast.WalkStop, err
	}
	w.WriteString("</div>\n")
	return ast.WalkSkipChildren, nil
}

// ChromaCSS returns light and dark token styles, keyed off <html data-theme>.
func ChromaCSS() string {
	var light, dark bytes.Buffer
	codeFormatter.WriteCSS(&light, styles.Get("github"))
	codeFormatter.WriteCSS(&dark, styles.Get("github-dark"))
	scope := func(css, prefix string) string {
		var out []string
		for _, line := range strings.Split(css, "\n") {
			if strings.Contains(line, ".chroma") {
				out = append(out, strings.ReplaceAll(line, ".chroma", prefix+" .chroma"))
			}
		}
		return strings.Join(out, "\n")
	}
	return scope(light.String(), `html:not([data-theme="dark"])`) + "\n" + scope(dark.String(), `html[data-theme="dark"]`)
}
