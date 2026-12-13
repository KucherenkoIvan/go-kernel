package webui_test

import (
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/KucherenkoIvan/go-kernel/webui"
)

func assetFiles() fstest.MapFS {
	return fstest.MapFS{
		"app.css":            &fstest.MapFile{Data: []byte("a{}")},
		"vendor/htmx.min.js": &fstest.MapFile{Data: []byte("/*htmx*/")},
		"my font.woff2":      &fstest.MapFile{Data: []byte("font")},
	}
}

func mustAssets(t *testing.T, fsys fs.FS) *webui.Assets {
	t.Helper()
	assets, err := webui.NewAssets(fsys, "/static")
	if err != nil {
		t.Fatal(err)
	}
	return assets
}

func mustURL(t *testing.T, a *webui.Assets, name string) string {
	t.Helper()
	u, err := a.URL(name)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAssets_URLChangesWithTheFileOnly(t *testing.T) {
	before := mustAssets(t, assetFiles())
	changed := assetFiles()
	changed["app.css"] = &fstest.MapFile{Data: []byte("a{color:red}")}
	after := mustAssets(t, changed)

	if a, b := mustURL(t, before, "app.css"), mustURL(t, after, "app.css"); a == b {
		t.Errorf("app.css changed and its URL stayed %q", a)
	}
	if a, b := mustURL(t, before, "vendor/htmx.min.js"), mustURL(t, after, "vendor/htmx.min.js"); a != b {
		t.Errorf("htmx.min.js didn't change and its URL went from %q to %q", a, b)
	}
	if u := mustURL(t, before, "vendor/htmx.min.js"); !strings.HasPrefix(u, "/static/vendor/htmx.min.js?v=") {
		t.Errorf("URL %q", u)
	}
	if u := mustURL(t, before, "my font.woff2"); !strings.HasPrefix(u, "/static/my%20font.woff2?v=") {
		t.Errorf("URL %q, want the path escaped", u)
	}
	if _, err := before.URL("missing.css"); err == nil {
		t.Error("an unknown asset got a URL")
	}
	if _, err := before.URL("vendor"); err == nil {
		t.Error("a directory got a URL")
	}
}

func TestAssets_Serving(t *testing.T) {
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	assets := mustAssets(t, assetFiles())
	assets.Mount(r)

	t.Run("a versioned URL is cached for good", func(t *testing.T) {
		w := do(r, "GET", mustURL(t, assets, "app.css"), nil)
		if w.Code != 200 || w.Body.String() != "a{}" {
			t.Fatalf("got %d %q", w.Code, w.Body.String())
		}
		if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") || !strings.Contains(cc, "max-age=31536000") {
			t.Errorf("Cache-Control %q", cc)
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
			t.Errorf("Content-Type %q", ct)
		}
	})

	t.Run("without the current version the browser revalidates", func(t *testing.T) {
		for _, path := range []string{"/static/app.css", "/static/app.css?v=0000000000000000"} {
			w := do(r, "GET", path, nil)
			if w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" {
				t.Fatalf("%s: got %d Cache-Control %q", path, w.Code, w.Header().Get("Cache-Control"))
			}
			etag := w.Header().Get("ETag")
			if etag == "" {
				t.Fatalf("%s: no ETag to revalidate with", path)
			}
			w = do(r, "GET", path, map[string]string{"If-None-Match": etag})
			if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
				t.Fatalf("%s revalidated: got %d with %d bytes, want 304", path, w.Code, w.Body.Len())
			}
		}
	})

	t.Run("nested and escaped names", func(t *testing.T) {
		for _, name := range []string{"vendor/htmx.min.js", "my font.woff2"} {
			if w := do(r, "GET", mustURL(t, assets, name), nil); w.Code != 200 {
				t.Errorf("%s: got %d", name, w.Code)
			}
		}
	})

	t.Run("HEAD", func(t *testing.T) {
		w := do(r, "HEAD", mustURL(t, assets, "app.css"), nil)
		if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "3" {
			t.Errorf("got %d, %d bytes, Content-Length %q", w.Code, w.Body.Len(), w.Header().Get("Content-Length"))
		}
	})

	t.Run("no listings, no files outside the tree", func(t *testing.T) {
		for _, path := range []string{"/static/", "/static/vendor", "/static/vendor/", "/static/missing.css", "/static/../go.mod"} {
			w := do(r, "GET", path, nil)
			if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "htmx") {
				t.Errorf("%s: got %d %q, want 404", path, w.Code, w.Body.String())
			}
		}
	})
}

func TestAssets_MountOnAGroupWithAPathPanics(t *testing.T) {
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	assets := mustAssets(t, assetFiles())
	defer func() {
		if recover() == nil {
			t.Fatal("mounted under /app, where the asset URLs don't point")
		}
	}()
	assets.Mount(r.Group("/app"))
}

// unseekable hides Seek, as an fs.FS that isn't embed.FS may.
type unseekable struct{ fs.FS }

func (u unseekable) Open(name string) (fs.File, error) {
	f, err := u.FS.Open(name)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err != nil || info.IsDir() {
		return f, err
	}
	return onlyFile{f}, nil
}

type onlyFile struct{ f fs.File }

func (o onlyFile) Stat() (fs.FileInfo, error) { return o.f.Stat() }
func (o onlyFile) Read(p []byte) (int, error) { return o.f.Read(p) }
func (o onlyFile) Close() error               { return o.f.Close() }

func TestAssets_FileSystemWithoutSeek(t *testing.T) {
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	assets := mustAssets(t, unseekable{assetFiles()})
	assets.Mount(r)

	if w := do(r, "GET", mustURL(t, assets, "app.css"), nil); w.Code != 200 || w.Body.String() != "a{}" {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
}

func TestNewAssets_EmptyTreeIsAnError(t *testing.T) {
	if _, err := webui.NewAssets(fstest.MapFS{}, "/static"); err == nil {
		t.Fatal("an empty tree was accepted")
	}
}

func TestNewAssets_NeedsAPrefix(t *testing.T) {
	for _, prefix := range []string{"", "/"} {
		if _, err := webui.NewAssets(assetFiles(), prefix); err == nil {
			t.Errorf("prefix %q was accepted", prefix)
		}
	}
	// the slashes around it don't matter
	assets, err := webui.NewAssets(assetFiles(), "static/")
	if err != nil {
		t.Fatal(err)
	}
	if u := mustURL(t, assets, "app.css"); !strings.HasPrefix(u, "/static/app.css?v=") {
		t.Errorf("URL %q", u)
	}
}

func TestWithAssets_TemplateFunc(t *testing.T) {
	assets := mustAssets(t, assetFiles())
	renderer, err := webui.NewRenderer(fstest.MapFS{
		"pages/ok.html":  &fstest.MapFile{Data: []byte(`<link href="{{asset "app.css"}}">`)},
		"pages/bad.html": &fstest.MapFile{Data: []byte(`<link href="{{asset "nope.css"}}">`)},
	}, webui.WithAssets(assets))
	if err != nil {
		t.Fatal(err)
	}
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	r.GET("/ok", func(c *gin.Context) { renderer.Render(c, http.StatusOK, "ok", nil) })
	r.GET("/bad", func(c *gin.Context) { renderer.Render(c, http.StatusOK, "bad", nil) })

	want := `<link href="` + mustURL(t, assets, "app.css") + `">`
	if w := do(r, "GET", "/ok", nil); w.Body.String() != want {
		t.Errorf("got %q, want %q", w.Body.String(), want)
	}
	if w := do(r, "GET", "/bad", nil); w.Code != http.StatusInternalServerError {
		t.Errorf("a page naming an unknown asset rendered: %d %q", w.Code, w.Body.String())
	}
}
