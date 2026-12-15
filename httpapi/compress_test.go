package httpapi_test

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
)

var page = "<!doctype html><p>" + strings.Repeat("a page long enough to compress. ", 64) + "</p>"

func compressRouter() *gin.Engine {
	r := httpapi.NewRouter(httpapi.WithCompression())
	r.GET("/page", func(c *gin.Context) {
		c.Header("Vary", "HX-Request")
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(page))
	})
	r.GET("/small", func(c *gin.Context) { c.Data(http.StatusOK, "text/plain", []byte("ok")) })
	r.GET("/image", func(c *gin.Context) { c.Data(http.StatusOK, "image/png", bytes.Repeat([]byte{1}, 4096)) })
	r.GET("/encoded", func(c *gin.Context) {
		c.Header("Content-Encoding", "br")
		c.Data(http.StatusOK, "text/css", bytes.Repeat([]byte{2}, 4096))
	})
	r.GET("/json", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"text": page}) })
	r.GET("/refused", func(c *gin.Context) { c.Data(http.StatusUnprocessableEntity, "text/html", []byte(page)) })
	r.GET("/redirect", func(c *gin.Context) { c.Redirect(http.StatusSeeOther, "/page") })
	r.GET("/empty", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.GET("/file", func(c *gin.Context) {
		c.Header("ETag", `"v1"`)
		http.ServeContent(c.Writer, c.Request, "file.html", time.Time{}, strings.NewReader(page))
	})
	return r
}

func get(r http.Handler, path string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func gunzip(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestCompress(t *testing.T) {
	r := compressRouter()
	gz := map[string]string{"Accept-Encoding": "gzip, deflate, br"}

	t.Run("a page goes out gzipped, with one Vary line", func(t *testing.T) {
		w := get(r, "/page", gz)
		if w.Code != 200 || w.Result().Header.Get("Content-Encoding") != "gzip" {
			t.Fatalf("%d, Content-Encoding %q", w.Code, w.Result().Header.Get("Content-Encoding"))
		}
		if got := gunzip(t, w.Body.Bytes()); got != page {
			t.Error("the body doesn't decode to the page")
		}
		if w.Body.Len() >= len(page) {
			t.Errorf("%d bytes gzipped, %d plain", w.Body.Len(), len(page))
		}
		if v := w.Result().Header.Values("Vary"); len(v) != 1 || v[0] != "HX-Request, Accept-Encoding" {
			t.Errorf("Vary %q", v)
		}
		if w.Result().Header.Get("Content-Length") != "" {
			t.Errorf("Content-Length %q on a gzipped body", w.Result().Header.Get("Content-Length"))
		}
	})

	t.Run("a client that doesn't accept gzip gets the page as it is", func(t *testing.T) {
		for _, accept := range []string{"", "br", "gzip;q=0", "identity"} {
			w := get(r, "/page", map[string]string{"Accept-Encoding": accept})
			if w.Result().Header.Get("Content-Encoding") != "" || w.Body.String() != page {
				t.Errorf("Accept-Encoding %q: Content-Encoding %q", accept, w.Result().Header.Get("Content-Encoding"))
			}
			if v := w.Result().Header.Values("Vary"); len(v) != 1 || !strings.Contains(v[0], "Accept-Encoding") {
				t.Errorf("Accept-Encoding %q: Vary %q", accept, v)
			}
		}
	})

	t.Run("JSON and error answers are text too", func(t *testing.T) {
		for _, path := range []string{"/json", "/refused"} {
			w := get(r, path, gz)
			if w.Result().Header.Get("Content-Encoding") != "gzip" {
				t.Errorf("%s: Content-Encoding %q", path, w.Result().Header.Get("Content-Encoding"))
			}
		}
		if w := get(r, "/refused", gz); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("/refused: status %d, want 422", w.Code)
		}
	})

	t.Run("small, binary and already encoded answers pass through", func(t *testing.T) {
		for path, want := range map[string]string{"/small": "", "/image": "", "/encoded": "br"} {
			w := get(r, path, gz)
			if got := w.Result().Header.Get("Content-Encoding"); got != want {
				t.Errorf("%s: Content-Encoding %q, want %q", path, got, want)
			}
		}
		if w := get(r, "/small", gz); w.Body.String() != "ok" {
			t.Errorf("/small: %q", w.Body.String())
		}
	})

	t.Run("statuses without a body keep their status", func(t *testing.T) {
		if w := get(r, "/redirect", gz); w.Code != http.StatusSeeOther || w.Result().Header.Get("Location") != "/page" {
			t.Errorf("/redirect: %d to %q", w.Code, w.Result().Header.Get("Location"))
		}
		if w := get(r, "/empty", gz); w.Code != http.StatusNoContent || w.Body.Len() != 0 {
			t.Errorf("/empty: %d with %d bytes", w.Code, w.Body.Len())
		}
		if w := get(r, "/nowhere", gz); w.Code != http.StatusNotFound {
			t.Errorf("/nowhere: %d", w.Code)
		}
	})

	t.Run("a gzipped answer's ETag is weak and revalidates", func(t *testing.T) {
		w := get(r, "/file", gz)
		etag := w.Result().Header.Get("ETag")
		if etag != `W/"v1"` {
			t.Fatalf("ETag %q", etag)
		}
		again := get(r, "/file", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": etag})
		if again.Code != http.StatusNotModified {
			t.Errorf("If-None-Match %s: %d, want 304", etag, again.Code)
		}
		plain := get(r, "/file", map[string]string{"If-None-Match": `"v1"`})
		if plain.Code != http.StatusNotModified {
			t.Errorf("plain If-None-Match: %d, want 304", plain.Code)
		}
	})

	t.Run("a range request gets the range of the page as it is", func(t *testing.T) {
		w := get(r, "/file", map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=0-9"})
		if w.Code != http.StatusPartialContent || w.Result().Header.Get("Content-Encoding") != "" || w.Body.String() != page[:10] {
			t.Errorf("%d, Content-Encoding %q, %q", w.Code, w.Result().Header.Get("Content-Encoding"), w.Body.String())
		}
	})
}

func TestAcceptsEncoding(t *testing.T) {
	for _, tc := range []struct {
		header, coding string
		want           bool
	}{
		{"gzip, deflate, br, zstd", "gzip", true},
		{"gzip, deflate, br, zstd", "br", true},
		{"GZIP", "gzip", true},
		{"gzip", "Gzip", true},
		{"gzip;q=0", "gzip", false},
		{"gzip; q=0.0", "gzip", false},
		{"gzip;Q=0.000", "gzip", false},
		{"gzip;x=1;q=0", "gzip", false},
		{"gzip;q=0.5", "gzip", true},
		{"*", "br", true},
		{"*;q=0", "gzip", false},
		{"*, gzip;q=0", "gzip", false},
		{"gzip;q=0, *", "gzip", false},
		{"identity", "gzip", false},
		{"", "gzip", false},
	} {
		if got := httpapi.AcceptsEncoding(tc.header, tc.coding); got != tc.want {
			t.Errorf("AcceptsEncoding(%q, %q) = %t, want %t", tc.header, tc.coding, got, tc.want)
		}
	}
}

func TestAddVary(t *testing.T) {
	h := http.Header{}
	h.Add("Vary", "HX-Request")
	h.Add("Vary", "accept-encoding, Origin")
	httpapi.AddVary(h, "Accept-Encoding", "HX-Boosted")
	if v := h.Values("Vary"); len(v) != 1 || v[0] != "HX-Request, accept-encoding, Origin, HX-Boosted" {
		t.Errorf("Vary %q", v)
	}
}

func TestCompress_WhatTheChainSees(t *testing.T) {
	gz := map[string]string{"Accept-Encoding": "gzip"}

	t.Run("a small answer counts as written, so a later error adds nothing", func(t *testing.T) {
		r := httpapi.NewRouter(httpapi.WithCompression())
		r.GET("/x", func(c *gin.Context) {
			c.String(http.StatusOK, "done")
			_ = c.Error(errors.New("logged, not sent"))
		})
		w := get(r, "/x", gz)
		if w.Code != http.StatusOK || w.Body.String() != "done" {
			t.Errorf("got %d %q", w.Code, w.Body.String())
		}
	})

	t.Run("a status gin set before the chain is kept", func(t *testing.T) {
		r := httpapi.NewRouter(httpapi.WithCompression())
		r.HandleMethodNotAllowed = true
		r.GET("/x", func(c *gin.Context) {})
		r.NoMethod(func(c *gin.Context) {})
		req := httptest.NewRequest(http.MethodPost, "/x", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("status %d, want 405", w.Code)
		}
	})

	t.Run("gin's own default bodies still go out", func(t *testing.T) {
		r := httpapi.NewRouter(httpapi.WithCompression())
		r.HandleMethodNotAllowed = true
		r.GET("/x", func(c *gin.Context) {})
		r.NoRoute(func(c *gin.Context) {})
		for _, tc := range []struct {
			method, path string
			status       int
			body         string
		}{
			{http.MethodPost, "/x", http.StatusMethodNotAllowed, "405 method not allowed"},
			{http.MethodGet, "/nowhere", http.StatusNotFound, "404 page not found"},
		} {
			for _, accept := range []string{"gzip", ""} {
				req := httptest.NewRequest(tc.method, tc.path, nil)
				req.Header.Set("Accept-Encoding", accept)
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				h := w.Result().Header
				if w.Code != tc.status || w.Body.String() != tc.body || !strings.HasPrefix(h.Get("Content-Type"), "text/plain") {
					t.Errorf("%s %s, Accept-Encoding %q: %d %q, Content-Type %q", tc.method, tc.path, accept, w.Code, w.Body.String(), h.Get("Content-Type"))
				}
				if v := h.Values("Vary"); len(v) != 1 || v[0] != "Accept-Encoding" {
					t.Errorf("%s %s: Vary %q", tc.method, tc.path, v)
				}
			}
		}
	})

	t.Run("an event stream is not buffered or gzipped, and flushes go out", func(t *testing.T) {
		r := httpapi.NewRouter(httpapi.WithCompression())
		r.GET("/events", func(c *gin.Context) {
			c.Header("Content-Type", "text/event-stream")
			_, _ = c.Writer.WriteString("data: one\n\n")
			c.Writer.Flush()
		})
		w := get(r, "/events", gz)
		if w.Result().Header.Get("Content-Encoding") != "" || w.Body.String() != "data: one\n\n" || !w.Flushed {
			t.Errorf("Content-Encoding %q, flushed %t, %q", w.Result().Header.Get("Content-Encoding"), w.Flushed, w.Body.String())
		}
	})

	t.Run("a flushed gzip stream decodes to everything written", func(t *testing.T) {
		r := httpapi.NewRouter(httpapi.WithCompression())
		r.GET("/stream", func(c *gin.Context) {
			c.Header("Content-Type", "text/plain")
			_, _ = c.Writer.WriteString(page)
			c.Writer.Flush()
			_, _ = c.Writer.WriteString("tail")
		})
		w := get(r, "/stream", gz)
		if w.Result().Header.Get("Content-Encoding") != "gzip" || gunzip(t, w.Body.Bytes()) != page+"tail" || !w.Flushed {
			t.Errorf("Content-Encoding %q, flushed %t", w.Result().Header.Get("Content-Encoding"), w.Flushed)
		}
	})

	t.Run("+json types are text", func(t *testing.T) {
		r := httpapi.NewRouter(httpapi.WithCompression())
		r.GET("/problem", func(c *gin.Context) {
			c.Data(http.StatusBadRequest, "application/problem+json", []byte(`{"detail":"`+strings.Repeat("x", 2048)+`"}`))
		})
		if w := get(r, "/problem", gz); w.Result().Header.Get("Content-Encoding") != "gzip" {
			t.Errorf("Content-Encoding %q", w.Result().Header.Get("Content-Encoding"))
		}
	})

	t.Run("http.ResponseController reaches the connection's writer", func(t *testing.T) {
		r := httpapi.NewRouter(httpapi.WithCompression())
		var err error
		r.GET("/x", func(c *gin.Context) {
			c.String(http.StatusOK, "ok")
			err = http.NewResponseController(c.Writer).Flush()
		})
		get(r, "/x", gz)
		if err != nil {
			t.Errorf("Flush through the controller: %v", err)
		}
	})
}
