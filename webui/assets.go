package webui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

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
type Assets struct {
	fsys   fs.FS
	prefix string
	hashes map[string]string
}

// NewAssets hashes every file in fsys, once: the files must not change
// while the app runs, which holds for an embed.FS. urlPrefix is the URL
// path the files are served under, "/static"; Mount registers it and URL
// builds on it. It can't be the root: Mount takes every GET under the
// prefix.
func NewAssets(fsys fs.FS, urlPrefix string) (*Assets, error) {
	a := &Assets{
		fsys:   fsys,
		prefix: "/" + strings.Trim(urlPrefix, "/"),
		hashes: map[string]string{},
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
		content, err := a.open(name)
		if err != nil {
			httpapi.Fail(c, fmt.Errorf("webui: opening asset %s: %w", name, err))
			return
		}
		defer func() { _ = content.Close() }()

		h := c.Writer.Header()
		h.Set("ETag", `"`+hash+`"`)
		if c.Query("v") == hash {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		http.ServeContent(c.Writer, c.Request, name, time.Time{}, content)
	}
	group := r.Group(a.prefix)
	group.GET("/*filepath", serve)
	group.HEAD("/*filepath", serve)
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
