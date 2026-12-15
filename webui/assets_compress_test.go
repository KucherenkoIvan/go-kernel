package webui_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/KucherenkoIvan/go-kernel/webui"
)

func textAssets() fstest.MapFS {
	css := strings.Repeat("/* a comment the minifier drops */\n.panel  {  color : #ff0000 ;  margin : 0px ;  }\n", 40)
	js := strings.Repeat("function   add ( first , second ) {\n  // a comment\n  return first + second ;\n}\n", 40)
	return fstest.MapFS{
		"app.css":     &fstest.MapFile{Data: []byte(css)},
		"ui.js":       &fstest.MapFile{Data: []byte(js)},
		"htmx.min.js": &fstest.MapFile{Data: []byte(js)},
		"small.css":   &fstest.MapFile{Data: []byte("a{}")},
		"font.woff2":  &fstest.MapFile{Data: bytes.Repeat([]byte("font"), 1000)},
	}
}

func decoded(t *testing.T, encoding string, body []byte) string {
	t.Helper()
	var r io.Reader
	switch encoding {
	case "br":
		r = brotli.NewReader(bytes.NewReader(body))
	case "gzip":
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r = zr
	default:
		return string(body)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("decoding %s: %v", encoding, err)
	}
	return string(b)
}

func TestAssets_Compression(t *testing.T) {
	files := textAssets()
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	assets := mustAssets(t, files)
	assets.Mount(r)
	url := mustURL(t, assets, "app.css")
	css := string(files["app.css"].Data)

	for _, tc := range []struct{ accept, want string }{
		{"gzip, deflate, br, zstd", "br"},
		{"gzip", "gzip"},
		{"br;q=0, gzip", "gzip"},
		{"*", "br"},
		{"*, br;q=0", "gzip"},
		{"", ""},
		{"identity", ""},
	} {
		t.Run("Accept-Encoding "+tc.accept, func(t *testing.T) {
			w := do(r, "GET", url, map[string]string{"Accept-Encoding": tc.accept})
			if w.Code != 200 {
				t.Fatalf("status %d", w.Code)
			}
			if got := w.Header().Get("Content-Encoding"); got != tc.want {
				t.Errorf("Content-Encoding %q, want %q", got, tc.want)
			}
			if got := decoded(t, tc.want, w.Body.Bytes()); got != css {
				t.Errorf("the body doesn't decode to the file")
			}
			if tc.want != "" && w.Body.Len() >= len(css) {
				t.Errorf("%s body is %d bytes, the file %d", tc.want, w.Body.Len(), len(css))
			}
			if v := w.Header().Values("Vary"); len(v) != 1 || v[0] != "Accept-Encoding" {
				t.Errorf("Vary %q", v)
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
				t.Errorf("Content-Type %q", ct)
			}
		})
	}

	t.Run("each coding has its own ETag, and each revalidates", func(t *testing.T) {
		seen := map[string]bool{}
		for _, accept := range []string{"br", "gzip", ""} {
			w := do(r, "GET", "/static/app.css", map[string]string{"Accept-Encoding": accept})
			etag := w.Header().Get("ETag")
			if seen[etag] {
				t.Errorf("ETag %s is shared by two codings", etag)
			}
			seen[etag] = true
			again := do(r, "GET", "/static/app.css", map[string]string{"Accept-Encoding": accept, "If-None-Match": etag})
			if again.Code != 304 {
				t.Errorf("Accept-Encoding %q with its ETag: %d, want 304", accept, again.Code)
			}
		}
	})

	t.Run("a compressed answer offers no ranges", func(t *testing.T) {
		for _, accept := range []string{"br", "gzip"} {
			w := do(r, "GET", url, map[string]string{"Accept-Encoding": accept})
			if ar := w.Result().Header.Get("Accept-Ranges"); ar != "" {
				t.Errorf("%s: Accept-Ranges %q", accept, ar)
			}
		}
		if ar := do(r, "GET", url, nil).Result().Header.Get("Accept-Ranges"); ar != "bytes" {
			t.Errorf("plain: Accept-Ranges %q, want bytes", ar)
		}
	})

	t.Run("a range request gets a range of the file as it is", func(t *testing.T) {
		w := do(r, "GET", url, map[string]string{"Accept-Encoding": "br, gzip", "Range": "bytes=0-15"})
		if w.Code != 206 || w.Result().Header.Get("Content-Encoding") != "" || w.Body.String() != css[:16] {
			t.Errorf("got %d, Content-Encoding %q, %q", w.Code, w.Result().Header.Get("Content-Encoding"), w.Body.String())
		}
	})

	t.Run("small files and binary files go out as they are", func(t *testing.T) {
		for _, name := range []string{"small.css", "font.woff2"} {
			w := do(r, "GET", mustURL(t, assets, name), map[string]string{"Accept-Encoding": "br, gzip"})
			if w.Header().Get("Content-Encoding") != "" || w.Body.String() != string(files[name].Data) {
				t.Errorf("%s: Content-Encoding %q, %d bytes", name, w.Header().Get("Content-Encoding"), w.Body.Len())
			}
			if v := w.Header().Get("Vary"); v != "" {
				t.Errorf("%s: Vary %q", name, v)
			}
		}
	})

	t.Run("files are served as written without WithMinify", func(t *testing.T) {
		w := do(r, "GET", mustURL(t, assets, "ui.js"), nil)
		if w.Body.String() != string(files["ui.js"].Data) {
			t.Error("ui.js changed")
		}
	})
}

func TestAssets_WithMinify(t *testing.T) {
	files := textAssets()
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	plain := mustAssets(t, files)
	assets, err := webui.NewAssets(files, "/static", webui.WithMinify())
	if err != nil {
		t.Fatal(err)
	}
	assets.Mount(r)

	if a, b := mustURL(t, plain, "app.css"), mustURL(t, assets, "app.css"); a != b {
		t.Errorf("the URL is %q minified and %q as written, want the hash of the file as written", b, a)
	}
	for _, name := range []string{"app.css", "ui.js"} {
		w := do(r, "GET", mustURL(t, assets, name), nil)
		body := w.Body.String()
		if len(body) >= len(files[name].Data)/2 || strings.Contains(body, "comment") {
			t.Errorf("%s: %d bytes of %d, %q", name, len(body), len(files[name].Data), body[:min(len(body), 80)])
		}
	}
	if !strings.Contains(do(r, "GET", "/static/app.css", nil).Body.String(), ".panel{color:red;margin:0}") {
		t.Error("app.css is not minified CSS")
	}
	w := do(r, "GET", mustURL(t, assets, "htmx.min.js"), nil)
	if w.Body.String() != string(files["htmx.min.js"].Data) {
		t.Error("a .min.js file was minified again")
	}
	w = do(r, "GET", mustURL(t, assets, "ui.js"), map[string]string{"Accept-Encoding": "gzip"})
	if got := decoded(t, "gzip", w.Body.Bytes()); got != do(r, "GET", "/static/ui.js", nil).Body.String() {
		t.Error("the gzip body is not the minified file")
	}
}

func TestAssets_BehindWithCompression(t *testing.T) {
	files := textAssets()
	files["notes.txt"] = &fstest.MapFile{Data: []byte(strings.Repeat("plain text notes. ", 100))}
	r := httpapi.NewRouter(httpapi.WithLogger(discard()), httpapi.WithCompression())
	assets := mustAssets(t, files)
	assets.Mount(r)

	for _, accept := range []string{"gzip", "br, gzip", ""} {
		w := do(r, "GET", "/static/app.css", map[string]string{"Accept-Encoding": accept})
		etag := w.Result().Header.Get("ETag")
		again := do(r, "GET", "/static/app.css", map[string]string{"Accept-Encoding": accept, "If-None-Match": etag})
		if again.Code != 304 {
			t.Errorf("Accept-Encoding %q, If-None-Match %s: %d, want 304", accept, etag, again.Code)
		}
		if v := w.Result().Header.Values("Vary"); len(v) != 1 || v[0] != "Accept-Encoding" {
			t.Errorf("Accept-Encoding %q: Vary %q", accept, v)
		}
	}
	w := do(r, "GET", mustURL(t, assets, "notes.txt"), map[string]string{"Accept-Encoding": "gzip"})
	if ct := w.Result().Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") || w.Result().Header.Get("Content-Encoding") != "gzip" {
		t.Errorf("notes.txt: Content-Type %q, Content-Encoding %q", ct, w.Result().Header.Get("Content-Encoding"))
	}
}

func TestErrorPages_BehindWithCompression(t *testing.T) {
	renderer, err := webui.NewRenderer(templates)
	if err != nil {
		t.Fatal(err)
	}
	r := httpapi.NewRouter(httpapi.WithLogger(discard()), httpapi.WithCompression())
	r.Group("/", webui.ErrorPages(renderer, "error",
		webui.WithLogger(discard()),
		webui.WithErrorStatus("coupon_exhausted", http.StatusConflict),
		webui.WithErrorFragment("error_line", "#error"),
	)).POST("/use", func(c *gin.Context) { httpapi.Fail(c, &couponExhaustedError{}) })

	w := do(r, "POST", "/use", map[string]string{"HX-Request": "true", "Accept-Encoding": "gzip, br"})
	if w.Code != http.StatusConflict || w.Body.String() != "<b>409 coupon_exhausted</b>" {
		t.Fatalf("got %d %q, want the error line alone", w.Code, w.Body.String())
	}
	if h := w.Result().Header; h.Get("HX-Retarget") != "#error" || h.Get("HX-Reswap") != "innerHTML" {
		t.Errorf("retarget %q reswap %q", h.Get("HX-Retarget"), h.Get("HX-Reswap"))
	}
}
