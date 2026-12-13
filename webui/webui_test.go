package webui_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/KucherenkoIvan/go-kernel/webui"
)

type couponExhaustedError struct{ ddd.DomainError }

func (e *couponExhaustedError) Error() string { return "coupon_exhausted" }

var templates = fstest.MapFS{
	"layouts/base.html": &fstest.MapFile{Data: []byte(
		`{{define "base"}}<html><title>{{block "title" .}}app{{end}}</title><body>{{block "content" .}}{{end}}</body></html>{{end}}`)},
	"partials/row.html": &fstest.MapFile{Data: []byte(
		`{{define "row"}}<li>{{.}}</li>{{end}}`)},
	"partials/error_line.html": &fstest.MapFile{Data: []byte(
		`{{define "error_line"}}<b>{{.Status}} {{.Code}}</b>{{end}}`)},
	"pages/items.html": &fstest.MapFile{Data: []byte(
		`{{define "title"}}items{{end}}{{define "content"}}<ul>{{range .Items}}{{template "row" .}}{{end}}</ul>{{end}}`)},
	"pages/error.html": &fstest.MapFile{Data: []byte(
		`{{define "content"}}<h1>{{.Status}}</h1><p>{{.Code}}</p>{{range $k, $v := .Details}}<i>{{$k}}={{$v}}</i>{{end}}<small>{{.RequestID}}</small>{{end}}`)},
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func setup(t *testing.T) (*gin.Engine, *webui.Renderer) {
	t.Helper()
	renderer, err := webui.NewRenderer(templates)
	if err != nil {
		t.Fatal(err)
	}
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	return r, renderer
}

func do(r *gin.Engine, method, path string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestRender_PageThroughLayout(t *testing.T) {
	r, renderer := setup(t)
	r.GET("/items", func(c *gin.Context) {
		renderer.Render(c, http.StatusOK, "items", gin.H{"Items": []string{"a", "b"}})
	})

	w := do(r, "GET", "/items", nil)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "<title>items</title>") ||
		!strings.Contains(body, "<li>a</li><li>b</li>") {
		t.Fatalf("got %d %q", w.Code, body)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content type %q", ct)
	}
}

func TestRenderFragment(t *testing.T) {
	r, renderer := setup(t)
	r.GET("/row", func(c *gin.Context) {
		renderer.RenderFragment(c, http.StatusOK, "row", "x")
	})

	w := do(r, "GET", "/row", nil)
	if w.Code != 200 || w.Body.String() != "<li>x</li>" {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
}

func TestRender_UnknownPageBecomesError(t *testing.T) {
	r, renderer := setup(t)
	r.GET("/nope", func(c *gin.Context) { renderer.Render(c, 200, "missing", nil) })

	w := do(r, "GET", "/nope", nil)
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "internal_error") {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
}

type quotaExceededError struct{ ddd.DomainError }

func (e *quotaExceededError) Error() string { return "quota_exceeded" }

func (e *quotaExceededError) ErrorDetails() map[string]string {
	return map[string]string{"limit": "10", "plan": "<b>free</b>"}
}

func TestErrorPages_TemplateGetsDomainErrorDetails(t *testing.T) {
	r, renderer := setup(t)
	web := r.Group("/", webui.ErrorPages(renderer, "error", webui.WithLogger(discard())))
	web.GET("/quota", func(c *gin.Context) { httpapi.Fail(c, fmt.Errorf("account 42: %w", &quotaExceededError{})) })
	web.GET("/plain", func(c *gin.Context) { httpapi.Fail(c, &couponExhaustedError{}) })

	w := do(r, "GET", "/quota", nil)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "<i>limit=10</i>") {
		t.Fatalf("got %d %q, want the details on the page", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "<b>free</b>") {
		t.Errorf("a detail went into the page unescaped: %q", w.Body.String())
	}

	if w := do(r, "GET", "/plain", nil); strings.Contains(w.Body.String(), "<i>") {
		t.Errorf("an error without details rendered some: %q", w.Body.String())
	}
}

// The coexistence contract: HTML group renders error pages, /api keeps JSON.
func TestErrorPages_CoexistWithJSON(t *testing.T) {
	r, renderer := setup(t)

	web := r.Group("/", webui.ErrorPages(renderer, "error",
		webui.WithLogger(discard()),
		webui.WithErrorStatus("coupon_exhausted", http.StatusConflict),
	))
	web.GET("/page-domain", func(c *gin.Context) { httpapi.Fail(c, &couponExhaustedError{}) })
	web.GET("/page-wrapped", func(c *gin.Context) {
		httpapi.Fail(c, fmt.Errorf("select on 10.0.0.5: %w", &couponExhaustedError{}))
	})
	web.GET("/page-internal", func(c *gin.Context) { httpapi.Fail(c, errors.New("db exploded")) })
	web.GET("/page-http", func(c *gin.Context) { httpapi.Fail(c, httpapi.NotFound("no_such_page")) })

	r.GET("/api/domain", func(c *gin.Context) { httpapi.Fail(c, &couponExhaustedError{}) })

	// HTML group: domain error → mapped status, rendered page with code + request id
	w := do(r, "GET", "/page-domain", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "<p>coupon_exhausted</p>") ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("domain page: %d %q", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "<small>") {
		t.Fatalf("request id missing: %q", w.Body.String())
	}

	// a wrapped domain error keeps its code and mapping, and the wrapping text stays out
	w = do(r, "GET", "/page-wrapped", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "<p>coupon_exhausted</p>") ||
		strings.Contains(w.Body.String(), "10.0.0.5") {
		t.Fatalf("wrapped domain page: %d %q", w.Code, w.Body.String())
	}

	// internals masked in HTML too
	w = do(r, "GET", "/page-internal", nil)
	if w.Code != 500 || !strings.Contains(w.Body.String(), "internal_error") ||
		strings.Contains(w.Body.String(), "db exploded") {
		t.Fatalf("internal page: %d %q", w.Code, w.Body.String())
	}

	// transport-level HTTPError keeps its explicit status
	if w = do(r, "GET", "/page-http", nil); w.Code != http.StatusNotFound {
		t.Fatalf("http error page: %d", w.Code)
	}

	// /api unaffected: same error, JSON contract
	w = do(r, "GET", "/api/domain", nil)
	if !strings.Contains(w.Body.String(), `"code":"coupon_exhausted"`) ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("api: %d %q", w.Code, w.Body.String())
	}
}

func TestStatic(t *testing.T) {
	r, _ := setup(t)
	assets := fstest.MapFS{"htmx.min.js": &fstest.MapFile{Data: []byte("/*htmx*/")}}
	webui.Static(r, "/static", assets) //nolint:staticcheck // deprecated, still covered

	w := do(r, "GET", "/static/htmx.min.js", nil)
	if w.Code != 200 || w.Body.String() != "/*htmx*/" || w.Header().Get("Cache-Control") == "" {
		t.Fatalf("got %d %q cache=%q", w.Code, w.Body.String(), w.Header().Get("Cache-Control"))
	}
}

func TestStatic_NoDirectoryListing(t *testing.T) {
	r, _ := setup(t)
	assets := fstest.MapFS{
		"app.css":            &fstest.MapFile{Data: []byte("a{}")},
		"vendor/htmx.min.js": &fstest.MapFile{Data: []byte("/*htmx*/")},
	}
	webui.Static(r, "/static", assets) //nolint:staticcheck // deprecated, still covered

	for _, dir := range []string{"/static/", "/static/vendor/"} {
		if w := do(r, "GET", dir, nil); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "htmx") {
			t.Fatalf("%s: got %d %q, want 404 and no listing", dir, w.Code, w.Body.String())
		}
	}
	if w := do(r, "GET", "/static/vendor/htmx.min.js", nil); w.Code != 200 {
		t.Fatalf("nested file: got %d", w.Code)
	}
}

func TestRender_PageWithoutLayouts(t *testing.T) {
	renderer, err := webui.NewRenderer(fstest.MapFS{
		"pages/hello.html": &fstest.MapFile{Data: []byte(`<h1>hello {{.}}</h1>`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	r.GET("/", func(c *gin.Context) { renderer.Render(c, http.StatusOK, "hello", "world") })

	if w := do(r, "GET", "/", nil); w.Code != 200 || w.Body.String() != "<h1>hello world</h1>" {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
}

// The other way to write a page without layouts: a template defined under
// the page's own name.
func TestRender_PageWithoutLayouts_NamedDefine(t *testing.T) {
	renderer, err := webui.NewRenderer(fstest.MapFS{
		"pages/hello.html": &fstest.MapFile{Data: []byte(`{{define "hello"}}<h1>hello {{.}}</h1>{{end}}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	r.GET("/", func(c *gin.Context) { renderer.Render(c, http.StatusOK, "hello", "world") })

	if w := do(r, "GET", "/", nil); w.Code != 200 || w.Body.String() != "<h1>hello world</h1>" {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
}

func TestWithFuncs_Accumulates(t *testing.T) {
	renderer, err := webui.NewRenderer(
		fstest.MapFS{"pages/p.html": &fstest.MapFile{Data: []byte(`{{one}}{{two}}`)}},
		webui.WithFuncs(template.FuncMap{"one": func() string { return "1" }}),
		webui.WithFuncs(template.FuncMap{"two": func() string { return "2" }}),
	)
	if err != nil {
		t.Fatalf("the second WithFuncs dropped the first: %v", err)
	}
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	r.GET("/", func(c *gin.Context) { renderer.Render(c, http.StatusOK, "p", nil) })
	if w := do(r, "GET", "/", nil); w.Body.String() != "12" {
		t.Fatalf("got %q", w.Body.String())
	}
}

func TestHTMXHelpers(t *testing.T) {
	r, _ := setup(t)
	r.GET("/go", func(c *gin.Context) { webui.Redirect(c, "/there") })

	// plain request → 303
	w := do(r, "GET", "/go", nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/there" {
		t.Fatalf("plain: %d %q", w.Code, w.Header().Get("Location"))
	}

	// htmx request → HX-Redirect header
	w = do(r, "GET", "/go", map[string]string{"HX-Request": "true"})
	if w.Code != http.StatusNoContent || w.Header().Get("HX-Redirect") != "/there" {
		t.Fatalf("htmx: %d %q", w.Code, w.Header().Get("HX-Redirect"))
	}
}

func TestWantsFragment(t *testing.T) {
	r, _ := setup(t)
	r.GET("/", func(c *gin.Context) { c.String(http.StatusOK, "%t", webui.WantsFragment(c)) })

	for _, tc := range []struct {
		name   string
		header map[string]string
		want   string
	}{
		{"a plain navigation gets the page", nil, "false"},
		{"an htmx request gets the fragment", map[string]string{"HX-Request": "true"}, "true"},
		{"htmx restoring history without a snapshot gets the page",
			map[string]string{"HX-Request": "true", "HX-History-Restore-Request": "true"}, "false"},
		{"a navigation through hx-boost gets the page",
			map[string]string{"HX-Request": "true", "HX-Boosted": "true"}, "false"},
	} {
		if got := do(r, "GET", "/", tc.header).Body.String(); got != tc.want {
			t.Errorf("%s: WantsFragment = %s", tc.name, got)
		}
	}
}

func TestRender_VaryOnHTMXHeaders(t *testing.T) {
	r, renderer := setup(t)
	r.GET("/items", func(c *gin.Context) {
		c.Header("Vary", "Accept-Encoding, hx-request")
		if webui.WantsFragment(c) {
			renderer.RenderFragment(c, http.StatusOK, "row", "x")
			return
		}
		renderer.Render(c, http.StatusOK, "items", gin.H{})
	})
	r.GET("/go", func(c *gin.Context) { webui.Redirect(c, "/there") })

	for _, tc := range []struct {
		path   string
		header map[string]string
		want   []string
	}{
		{"/items", nil, []string{"Accept-Encoding, hx-request", "HX-History-Restore-Request", "HX-Boosted"}},
		{"/items", map[string]string{"HX-Request": "true"}, []string{"Accept-Encoding, hx-request", "HX-History-Restore-Request", "HX-Boosted"}},
		{"/go", nil, []string{"HX-Request", "HX-History-Restore-Request", "HX-Boosted"}},
	} {
		got := do(r, "GET", tc.path, tc.header).Header().Values("Vary")
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("%s %v: Vary = %q, want %q", tc.path, tc.header, got, tc.want)
		}
	}
}

func TestErrorPages_HTMXAction(t *testing.T) {
	htmx := map[string]string{"HX-Request": "true"}
	restore := map[string]string{"HX-Request": "true", "HX-History-Restore-Request": "true"}
	boosted := map[string]string{"HX-Request": "true", "HX-Boosted": "true"}
	fail := func(c *gin.Context) { httpapi.Fail(c, &couponExhaustedError{}) }

	t.Run("without a fragment the error page replaces the body", func(t *testing.T) {
		r, renderer := setup(t)
		r.Group("/", webui.ErrorPages(renderer, "error", webui.WithLogger(discard()))).POST("/use", fail)

		w := do(r, "POST", "/use", htmx)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "<html>") {
			t.Fatalf("got %d %q, want the page at 400", w.Code, w.Body.String())
		}
		if w.Header().Get("HX-Retarget") != "body" || w.Header().Get("HX-Reswap") != "innerHTML" {
			t.Fatalf("retarget %q reswap %q", w.Header().Get("HX-Retarget"), w.Header().Get("HX-Reswap"))
		}
	})

	t.Run("with a fragment it goes to the named slot at the error's status", func(t *testing.T) {
		r, renderer := setup(t)
		r.Group("/", webui.ErrorPages(renderer, "error",
			webui.WithLogger(discard()),
			webui.WithErrorStatus("coupon_exhausted", http.StatusConflict),
			webui.WithErrorFragment("error_line", "#error"),
		)).POST("/use", fail)

		w := do(r, "POST", "/use", htmx)
		if w.Code != http.StatusConflict || w.Body.String() != "<b>409 coupon_exhausted</b>" {
			t.Fatalf("got %d %q", w.Code, w.Body.String())
		}
		if w.Header().Get("HX-Retarget") != "#error" || w.Header().Get("HX-Reswap") != "innerHTML" {
			t.Fatalf("retarget %q reswap %q", w.Header().Get("HX-Retarget"), w.Header().Get("HX-Reswap"))
		}
		// an hx-select the failed element inherits must not filter the error out
		if w.Header().Get("HX-Reselect") == "" {
			t.Error("no HX-Reselect on the error fragment")
		}

		// a plain request, a history restore and a boosted navigation still
		// get the page, untargeted
		for _, header := range []map[string]string{nil, restore, boosted} {
			w := do(r, "POST", "/use", header)
			if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "<html>") || w.Header().Get("HX-Retarget") != "" || w.Header().Get("HX-Reselect") != "" {
				t.Fatalf("%v: got %d %q retarget %q", header, w.Code, w.Body.String(), w.Header().Get("HX-Retarget"))
			}
		}
	})

	t.Run("a fragment without a target keeps the request's own target", func(t *testing.T) {
		r, renderer := setup(t)
		r.Group("/", webui.ErrorPages(renderer, "error",
			webui.WithLogger(discard()), webui.WithErrorFragment("error_line", ""),
		)).POST("/use", fail)

		w := do(r, "POST", "/use", htmx)
		if w.Body.String() != "<b>400 coupon_exhausted</b>" || w.Header().Get("HX-Retarget") != "" || w.Header().Get("HX-Reswap") != "" {
			t.Fatalf("got %q retarget %q reswap %q", w.Body.String(), w.Header().Get("HX-Retarget"), w.Header().Get("HX-Reswap"))
		}
	})
}

// When the error answer itself can't render, the JSON middleware answers,
// and htmx must not put that answer anywhere on the page.
func TestErrorPages_RenderFailureIsNotSwapped(t *testing.T) {
	broken := fstest.MapFS{
		"partials/broken_line.html": &fstest.MapFile{Data: []byte(`{{define "broken_line"}}{{.NoSuchField}}{{end}}`)},
		"pages/error.html":          &fstest.MapFile{Data: []byte(`{{.NoSuchField}}`)},
	}
	for _, tc := range []struct {
		name string
		opts []webui.ErrorPagesOption
	}{
		{"the error fragment fails", []webui.ErrorPagesOption{webui.WithErrorFragment("broken_line", "#error")}},
		{"the error page fails", nil},
	} {
		renderer, err := webui.NewRenderer(broken)
		if err != nil {
			t.Fatal(err)
		}
		r := httpapi.NewRouter(httpapi.WithLogger(discard()))
		r.Group("/", webui.ErrorPages(renderer, "error", append(tc.opts, webui.WithLogger(discard()))...)).
			POST("/use", func(c *gin.Context) { httpapi.Fail(c, &couponExhaustedError{}) })

		w := do(r, "POST", "/use", map[string]string{"HX-Request": "true"})
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "internal_error") {
			t.Fatalf("%s: got %d %q, want the masked JSON 500", tc.name, w.Code, w.Body.String())
		}
		if w.Header().Get("HX-Retarget") != "" || w.Header().Get("HX-Reselect") != "" || w.Header().Get("HX-Reswap") != "none" {
			t.Errorf("%s: retarget %q reselect %q reswap %q, want only reswap none",
				tc.name, w.Header().Get("HX-Retarget"), w.Header().Get("HX-Reselect"), w.Header().Get("HX-Reswap"))
		}
	}
}

// A mistyped page or fragment name is a wiring mistake: it fails at
// startup, not on the first error a user runs into.
func TestErrorPages_UnknownNamesPanic(t *testing.T) {
	_, renderer := setup(t)
	for name, build := range map[string]func(){
		"unknown page":     func() { webui.ErrorPages(renderer, "no_such_page") },
		"unknown fragment": func() { webui.ErrorPages(renderer, "error", webui.WithErrorFragment("no_such_partial", "#error")) },
		"empty fragment":   func() { webui.WithErrorFragment("", "#error") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: accepted", name)
				}
			}()
			build()
		}()
	}
}

func TestHTMXConfig_TemplateFunc(t *testing.T) {
	renderer, err := webui.NewRenderer(fstest.MapFS{
		"pages/p.html": &fstest.MapFile{Data: []byte(`<head>{{htmxConfig}}</head>`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	r.GET("/", func(c *gin.Context) { renderer.Render(c, http.StatusOK, "p", nil) })

	body := do(r, "GET", "/", nil).Body.String()
	const open, end = `<head><meta name="htmx-config" content='`, `'></head>`
	if !strings.HasPrefix(body, open) || !strings.HasSuffix(body, end) {
		t.Fatalf("got %q, want the meta tag unescaped", body)
	}
	var cfg struct {
		HistoryCacheSize     *int `json:"historyCacheSize"`
		RefreshOnHistoryMiss bool `json:"refreshOnHistoryMiss"`
		ResponseHandling     []struct {
			Code string `json:"code"`
			Swap bool   `json:"swap"`
		} `json:"responseHandling"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(body, open), end)), &cfg); err != nil {
		t.Fatalf("the content is not JSON: %v", err)
	}
	if cfg.HistoryCacheSize == nil || *cfg.HistoryCacheSize != 0 || !cfg.RefreshOnHistoryMiss {
		t.Errorf("historyCacheSize = %v, refreshOnHistoryMiss = %t, want 0 and true", cfg.HistoryCacheSize, cfg.RefreshOnHistoryMiss)
	}
	swaps := map[string]bool{}
	for _, h := range cfg.ResponseHandling {
		swaps[h.Code] = h.Swap
	}
	if swaps["204"] || !swaps["[23].."] || !swaps["[45].."] {
		t.Errorf("responseHandling swaps = %v, want 204 off and the rest on", swaps)
	}
}
