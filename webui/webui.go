// Package webui is the HTML presentation kit for Gin — server-rendered
// pages and htmx fragments over embedded templates, with error pages that
// coexist with httpapi's JSON contract (HTML routes render pages, /api keeps
// JSON; both flow through httpapi.Fail).
//
// Template convention:
//
//	layouts/base.html   # the shell: defines "base", renders {{block "content" .}}
//	partials/*.html     # shared fragments (also served standalone to htmx)
//	pages/*.html        # one page per file; defines "content" (+ optional blocks)
//
// One embed.FS holds all three in a small app. With features, the shell
// (layout, error page, shared partials) is one renderer and each feature
// extends it with the pages and partials in its own folder (Extend).
//
// Presentation is an adapter: templates render read-models, never aggregates.
package webui

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	texttemplate "text/template"
	"text/template/parse"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
)

// Renderer holds the parsed template sets: one per page (layouts + partials
// + the page), plus a shared set for standalone fragments.
type Renderer struct {
	funcs template.FuncMap
	// shared (layouts + partials) and partials are the sets the others are
	// cloned from. They are never executed: html/template refuses to clone
	// a set after it has run, and Extend clones long after startup's first
	// render may have happened.
	shared   *template.Template
	partials *template.Template

	pages     map[string]*template.Template
	fragments *template.Template

	// where each shared template name and each page came from, to name
	// both sides of a clash
	sharedFrom map[string]string
	pageFrom   map[string]string
}

type rendererConfig struct {
	funcs template.FuncMap
}

// Option customizes NewRenderer and Extend.
type Option func(*rendererConfig)

// WithFuncs adds template functions available to all pages and fragments.
// May be given multiple times; a later function replaces an earlier one of
// the same name, the built-in htmxConfig included.
func WithFuncs(funcs template.FuncMap) Option {
	return func(c *rendererConfig) { maps.Copy(c.funcs, funcs) }
}

// NewRenderer parses templates from fsys (typically an embed.FS, via fs.Sub
// when the files live under a subdirectory).
//
// A name shared by all pages has one definition: two layout or partial
// files that define the same template are an error naming both, where
// html/template would silently keep the last. Pages are exempt, since
// overriding a layout's block is what a page does.
//
// Every renderer has the template function htmxConfig, for the layout's
// head before the htmx script:
//
//	<head>{{htmxConfig}}<script src="{{asset "htmx.min.js"}}"></script></head>
//
// It emits the htmx-config meta tag that makes htmx 2 reload the page on
// Back and Forward instead of restoring a snapshot (historyCacheSize 0,
// refreshOnHistoryMiss), and swap 4xx and 5xx answers instead of dropping
// them. ErrorPages relies on the last. An app that writes its own
// htmx-config tag has to keep all three settings.
func NewRenderer(fsys fs.FS, opts ...Option) (*Renderer, error) {
	cfg := &rendererConfig{funcs: template.FuncMap{"htmxConfig": htmxConfig}}
	for _, opt := range opts {
		opt(cfg)
	}
	r := &Renderer{
		funcs:      cfg.funcs,
		shared:     template.New("").Funcs(cfg.funcs),
		pages:      map[string]*template.Template{},
		sharedFrom: map[string]string{},
		pageFrom:   map[string]string{},
	}
	pages, _, err := r.add(fsys)
	if err != nil {
		return nil, err
	}
	if pages == 0 {
		return nil, fmt.Errorf("webui: no pages/*.html found — wrong fs.Sub path?")
	}
	return r, nil
}

// Extend returns a renderer for one feature: everything the receiver has,
// plus the pages/*.html and partials/*.html in fsys (layouts stay with the
// shell: layouts/*.html in fsys is an error). The receiver is the
// shell (the layout, the error page, the partials every page uses) and is
// not changed, so each feature keeps its templates in its own folder and
// its partial names to itself:
//
//	shell, err := webui.NewRenderer(shellTemplates, webui.WithAssets(assets))
//	orders, err := shell.Extend(ordersTemplates) // in the orders feature
//
// The feature's pages render inside the shell's layout and can use the
// shell's partials and functions; opts add functions for this feature
// only. A page named like one of the shell's, or a partial defining a
// template the shell already defines, is an error naming both files.
func (r *Renderer) Extend(fsys fs.FS, opts ...Option) (*Renderer, error) {
	if layouts, _ := fs.Glob(fsys, "layouts/*.html"); len(layouts) > 0 {
		return nil, fmt.Errorf("webui: extending with %s: layouts belong to the renderer being extended", layouts[0])
	}
	cfg := &rendererConfig{funcs: maps.Clone(r.funcs)}
	for _, opt := range opts {
		opt(cfg)
	}
	shared, err := r.shared.Clone()
	if err != nil {
		return nil, fmt.Errorf("webui: extending: %w", err)
	}
	child := &Renderer{
		funcs:      cfg.funcs,
		shared:     shared.Funcs(cfg.funcs),
		pages:      maps.Clone(r.pages),
		sharedFrom: make(map[string]string, len(r.sharedFrom)),
		pageFrom:   make(map[string]string, len(r.pageFrom)),
	}
	if r.partials != nil {
		if child.partials, err = r.partials.Clone(); err != nil {
			return nil, fmt.Errorf("webui: extending: %w", err)
		}
		child.partials.Funcs(cfg.funcs)
	}
	for name, file := range r.sharedFrom {
		child.sharedFrom[name] = inherited(file)
	}
	for name, file := range r.pageFrom {
		child.pageFrom[name] = inherited(file)
	}
	pages, partials, err := child.add(fsys)
	if err != nil {
		return nil, err
	}
	if pages+partials == 0 {
		return nil, fmt.Errorf("webui: no pages/*.html or partials/*.html found — wrong fs.Sub path?")
	}
	return child, nil
}

const inheritedPrefix = "the extended renderer's "

func inherited(file string) string {
	if strings.HasPrefix(file, inheritedPrefix) {
		return file
	}
	return inheritedPrefix + file
}

// add parses the layouts, partials and pages of fsys into the renderer and
// reports how many page and partial files it found.
func (r *Renderer) add(fsys fs.FS) (pages, partials int, err error) {
	layoutFiles, _ := fs.Glob(fsys, "layouts/*.html")
	partialFiles, _ := fs.Glob(fsys, "partials/*.html")
	pageFiles, _ := fs.Glob(fsys, "pages/*.html")

	for i, file := range append(layoutFiles, partialFiles...) {
		src, err := fs.ReadFile(fsys, file)
		if err != nil {
			return 0, 0, fmt.Errorf("webui: reading %s: %w", file, err)
		}
		names, err := definedIn(file, src, r.funcs)
		if err != nil {
			return 0, 0, err
		}
		for _, name := range names {
			if other, ok := r.sharedFrom[name]; ok {
				return 0, 0, fmt.Errorf("webui: template %q is defined in both %s and %s", name, other, file)
			}
			r.sharedFrom[name] = file
		}
		if _, err := r.shared.New(path.Base(file)).Parse(string(src)); err != nil {
			return 0, 0, fmt.Errorf("webui: parsing %s: %w", file, err)
		}
		if i < len(layoutFiles) {
			continue
		}
		if r.partials == nil {
			r.partials = template.New("").Funcs(r.funcs)
		}
		if _, err := r.partials.New(path.Base(file)).Parse(string(src)); err != nil {
			return 0, 0, fmt.Errorf("webui: parsing %s: %w", file, err)
		}
	}

	for _, file := range pageFiles {
		name := strings.TrimSuffix(path.Base(file), ".html")
		if other, ok := r.pageFrom[name]; ok {
			return 0, 0, fmt.Errorf("webui: page %q exists in both %s and %s", name, other, file)
		}
		r.pageFrom[name] = file
		src, err := fs.ReadFile(fsys, file)
		if err != nil {
			return 0, 0, fmt.Errorf("webui: reading %s: %w", file, err)
		}
		t, err := r.shared.Clone()
		if err != nil {
			return 0, 0, fmt.Errorf("webui: parsing page %s: %w", file, err)
		}
		if _, err := t.New(path.Base(file)).Parse(string(src)); err != nil {
			return 0, 0, fmt.Errorf("webui: parsing page %s: %w", file, err)
		}
		r.pages[name] = t
	}

	if r.partials != nil {
		if r.fragments, err = r.partials.Clone(); err != nil {
			return 0, 0, fmt.Errorf("webui: parsing partials: %w", err)
		}
	}
	return len(pageFiles), len(partialFiles), nil
}

// definedIn lists the templates a file gives a body to: its {{define}} and
// {{block}} names, and the file's own name when it has content outside
// them.
func definedIn(file string, src []byte, funcs template.FuncMap) ([]string, error) {
	scratch, err := texttemplate.New(path.Base(file)).Funcs(texttemplate.FuncMap(funcs)).Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("webui: parsing %s: %w", file, err)
	}
	var names []string
	for _, t := range scratch.Templates() {
		if t.Tree != nil && !parse.IsEmptyTree(t.Root) {
			names = append(names, t.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

func (r *Renderer) hasPage(page string) bool { return r.pages[page] != nil }

func (r *Renderer) hasFragment(fragment string) bool {
	return r.fragments != nil && r.fragments.Lookup(fragment) != nil
}

// Render writes a full page: the "base" layout template when layouts exist,
// the page's own template otherwise. Output is buffered — a template error
// becomes a proper error response, never a half-written page.
func (r *Renderer) Render(c *gin.Context, status int, page string, data any) {
	t, ok := r.pages[page]
	if !ok {
		httpapi.Fail(c, fmt.Errorf("webui: unknown page %q", page))
		return
	}
	// Without layouts the page renders on its own: the template it defines
	// under its own name if it has one, else the file's top-level body,
	// which ParseFS names after the file.
	root := page + ".html"
	if own := t.Lookup(page); own != nil && own.Tree != nil {
		root = page
	}
	if t.Lookup("base") != nil {
		root = "base"
	}
	r.execute(c, t, root, status, data)
}

// RenderFragment writes a single named partial — the htmx response shape.
// Both Render and RenderFragment add Vary for the htmx request headers, so
// a cache never hands a fragment to a request for the page.
func (r *Renderer) RenderFragment(c *gin.Context, status int, fragment string, data any) {
	if !r.hasFragment(fragment) {
		httpapi.Fail(c, fmt.Errorf("webui: unknown fragment %q", fragment))
		return
	}
	r.execute(c, r.fragments, fragment, status, data)
}

func (r *Renderer) execute(c *gin.Context, t *template.Template, name string, status int, data any) {
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		httpapi.Fail(c, fmt.Errorf("webui: rendering %s: %w", name, err))
		return
	}
	varyOnHTMX(c)
	c.Data(status, "text/html; charset=utf-8", buf.Bytes())
}
