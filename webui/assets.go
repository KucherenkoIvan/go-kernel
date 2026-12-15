package webui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/tdewolff/minify/v2"
	"github.com/tdewolff/minify/v2/css"
	"github.com/tdewolff/minify/v2/js"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
)

// Assets serves embedded static files (vendored htmx, css, images) under
// URLs that change when a file's content does, so a browser never runs new
// HTML against the CSS and JS of the previous build:
//
//	//go:embed static
//	var staticFS embed.FS
//
//	sub, _ := fs.Sub(staticFS, "static")
//	assets, err := webui.NewAssets(sub, "/static")
//	renderer, err := webui.NewRenderer(templates, webui.WithAssets(assets))
//	assets.Mount(r)
//
// and in a template:
//
//	<link rel="stylesheet" href="{{asset "app.css"}}">
//
// Text files (CSS, JavaScript, SVG, JSON, XML, HTML, source maps, plain
// text) of httpapi.CompressMinSize bytes or more go out compressed to a
// client that accepts it, brotli before gzip. Each file is compressed
// once, on its first request, and kept: the app starts as fast as
// without, and no request compresses anything twice.
type Assets struct {
	fsys   fs.FS
	prefix string
	minify bool
	hashes map[string]string
	texts  map[string]*textAsset
}

// AssetsOption customizes NewAssets.
type AssetsOption func(*Assets)

// WithMinify serves CSS and JavaScript minified. The files in the tree stay
// as written, and the URL hash is of the file as written. Files named
// *.min.js and *.min.css, and files the minifier can't parse, are served
// as they are.
func WithMinify() AssetsOption {
	return func(a *Assets) { a.minify = true }
}

// textAsset is a text file as it is served: minified when asked, with
// its compressed forms when they are smaller.
type textAsset struct {
	once   sync.Once
	err    error
	plain  []byte
	gzip   []byte
	brotli []byte
}

// NewAssets hashes every file in fsys, once: the files must not change
// while the app runs, which holds for an embed.FS. urlPrefix is the URL
// path the files are served under, "/static"; Mount registers it and URL
// builds on it. It can't be the root: Mount takes every GET under the
// prefix.
func NewAssets(fsys fs.FS, urlPrefix string, opts ...AssetsOption) (*Assets, error) {
	a := &Assets{
		fsys:   fsys,
		prefix: "/" + strings.Trim(urlPrefix, "/"),
		hashes: map[string]string{},
		texts:  map[string]*textAsset{},
	}
	for _, opt := range opts {
		opt(a)
	}
	if a.prefix == "/" {
		return nil, fmt.Errorf("webui: assets need a URL prefix of their own, such as /static")
	}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		f, err := fsys.Open(name)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		sum := sha256.New()
		if _, err := io.Copy(sum, f); err != nil {
			return err
		}
		a.hashes[name] = hex.EncodeToString(sum.Sum(nil))[:16]
		if isText(name) {
			a.texts[name] = &textAsset{}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("webui: hashing assets: %w", err)
	}
	if len(a.hashes) == 0 {
		return nil, fmt.Errorf("webui: no asset files found — wrong fs.Sub path?")
	}
	return a, nil
}

// URL returns the versioned URL of the file name ("app.css",
// "vendor/htmx.min.js"): its path under the prefix with the content hash as
// the query. A name that is not a file is an error, so a mistyped asset
// fails the page that names it instead of loading nothing.
func (a *Assets) URL(name string) (string, error) {
	hash, ok := a.hashes[name]
	if !ok {
		return "", fmt.Errorf("webui: unknown asset %q", name)
	}
	u := url.URL{Path: a.prefix + "/" + name, RawQuery: "v=" + hash}
	return u.String(), nil
}

// Mount serves the files under the URL prefix. It takes the router itself
// and panics on a group with a path of its own, where the files would be
// served under URLs that Assets.URL doesn't produce.
//
// A versioned URL is answered with a year of immutable caching: the URL
// changes with the content, so the browser never asks again. A file asked
// for without its current version, such as a font named inside a
// stylesheet, is answered with no-cache and an ETag, so the browser
// revalidates every time and gets a 304 until the file changes. Only files
// are served: a directory answers 404.
func (a *Assets) Mount(r gin.IRouter) {
	if g, ok := r.(interface{ BasePath() string }); ok && g.BasePath() != "/" {
		panic(fmt.Sprintf("webui: Assets.Mount on a group with the path %q: mount on the router itself", g.BasePath()))
	}
	serve := func(c *gin.Context) {
		name := strings.TrimPrefix(c.Param("filepath"), "/")
		hash, ok := a.hashes[name]
		if !ok {
			httpapi.Fail(c, httpapi.NotFound("not_found"))
			return
		}
		h := c.Writer.Header()
		etag := `"` + hash
		if c.Query("v") == hash {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		if text, ok := a.texts[name]; ok {
			body, err := a.text(name, text)
			if err != nil {
				httpapi.Fail(c, fmt.Errorf("webui: reading asset %s: %w", name, err))
				return
			}
			if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
				h.Set("Content-Type", ct)
			} else {
				h.Set("Content-Type", http.DetectContentType(body))
			}
			if text.gzip != nil || text.brotli != nil {
				httpapi.AddVary(h, "Accept-Encoding")
				accept := c.GetHeader("Accept-Encoding")
				if c.GetHeader("Range") != "" {
					accept = ""
				}
				switch {
				case text.brotli != nil && httpapi.AcceptsEncoding(accept, "br"):
					body, etag = text.brotli, etag+"-br"
					h.Set("Content-Encoding", "br")
				case text.gzip != nil && httpapi.AcceptsEncoding(accept, "gzip"):
					body, etag = text.gzip, etag+"-gzip"
					h.Set("Content-Encoding", "gzip")
				}
			}
			h.Set("ETag", etag+`"`)
			var w http.ResponseWriter = c.Writer
			if h.Get("Content-Encoding") != "" {
				w = noRanges{c.Writer}
			}
			http.ServeContent(w, c.Request, name, time.Time{}, bytes.NewReader(body))
			return
		}
		content, err := a.open(name)
		if err != nil {
			httpapi.Fail(c, fmt.Errorf("webui: opening asset %s: %w", name, err))
			return
		}
		defer func() { _ = content.Close() }()
		h.Set("ETag", etag+`"`)
		http.ServeContent(c.Writer, c.Request, name, time.Time{}, content)
	}
	group := r.Group(a.prefix)
	group.GET("/*filepath", serve)
	group.HEAD("/*filepath", serve)
}

// text prepares a text file once: reads it, minifies it when asked, and
// keeps the compressed forms that came out smaller.
func (a *Assets) text(name string, t *textAsset) ([]byte, error) {
	t.once.Do(func() {
		src, err := fs.ReadFile(a.fsys, name)
		if err != nil {
			t.err = err
			return
		}
		t.plain = src
		defer func() {
			if recover() != nil {
				t.plain, t.gzip, t.brotli = src, nil, nil
			}
		}()
		b := src
		if a.minify {
			b = minified(name, b)
		}
		t.plain = b
		if len(b) < httpapi.CompressMinSize {
			return
		}
		var gz bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
		_, _ = zw.Write(b)
		_ = zw.Close()
		if gz.Len() < len(b) {
			t.gzip = gz.Bytes()
		}
		var br bytes.Buffer
		bw := brotli.NewWriterLevel(&br, brotliLevel)
		_, _ = bw.Write(b)
		_ = bw.Close()
		if br.Len() < len(b) {
			t.brotli = br.Bytes()
		}
	})
	return t.plain, t.err
}

// brotliLevel trades a few percent of size for speed: level 11 took ~20x
// as long on a typical app's CSS and JS, on the request that waits for it.
const brotliLevel = 9

var minifier = func() *minify.M {
	m := minify.New()
	m.AddFunc("text/css", css.Minify)
	m.AddFunc("text/javascript", js.Minify)
	return m
}()

// minified returns b minified, or b as it is when it is not CSS or
// JavaScript, is minified already, or doesn't minify.
func minified(name string, b []byte) []byte {
	if strings.HasSuffix(name, ".min.js") || strings.HasSuffix(name, ".min.css") {
		return b
	}
	var mediatype string
	switch path.Ext(name) {
	case ".css":
		mediatype = "text/css"
	case ".js", ".mjs":
		mediatype = "text/javascript"
	default:
		return b
	}
	out, err := minifier.Bytes(mediatype, b)
	if err != nil {
		return b
	}
	return out
}

func isText(name string) bool {
	switch path.Ext(name) {
	case ".css", ".js", ".mjs", ".svg", ".json", ".txt", ".map", ".xml", ".html":
		return true
	}
	return false
}

// noRanges keeps http.ServeContent from offering ranges of a compressed
// form: a range request gets the file as written, a different form.
type noRanges struct{ http.ResponseWriter }

func (w noRanges) WriteHeader(code int) {
	w.Header().Del("Accept-Ranges")
	w.ResponseWriter.WriteHeader(code)
}

type bytesFile struct{ *bytes.Reader }

func (bytesFile) Close() error { return nil }

// open returns the file for http.ServeContent, which needs to seek. Files
// of embed.FS can; a file of an fs.FS that can't is read into memory.
func (a *Assets) open(name string) (io.ReadSeekCloser, error) {
	f, err := a.fsys.Open(name)
	if err != nil {
		return nil, err
	}
	if seeker, ok := f.(io.ReadSeekCloser); ok {
		return seeker, nil
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return bytesFile{bytes.NewReader(b)}, nil
}

// WithAssets registers the template function asset, which is Assets.URL:
//
//	<script src="{{asset "htmx.min.js"}}"></script>
func WithAssets(a *Assets) Option {
	return WithFuncs(map[string]any{"asset": a.URL})
}
