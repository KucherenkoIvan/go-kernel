package httpapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
)

func guardedRouter(mw ...gin.HandlerFunc) *gin.Engine {
	r := httpapi.NewRouter(httpapi.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	r.Use(mw...)
	ok := func(c *gin.Context) { c.String(http.StatusOK, "ok") }
	r.GET("/", ok)
	r.POST("/", ok)
	r.DELETE("/", ok)
	return r
}

func send(r *gin.Engine, method, host string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/", nil)
	req.Host = host
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestAllowedHosts(t *testing.T) {
	r := guardedRouter(httpapi.AllowedHosts(httpapi.LoopbackHosts("8080")...))

	for _, tc := range []struct {
		host string
		want int
	}{
		{"localhost:8080", http.StatusOK},
		{"LocalHost:8080", http.StatusOK},
		{"127.0.0.1:8080", http.StatusOK},
		{"[::1]:8080", http.StatusOK},
		// a rebinding page keeps its own name in Host
		{"evil.example.net:8080", http.StatusForbidden},
		{"localhost.evil.example.net:8080", http.StatusForbidden},
		{"localhost:8081", http.StatusForbidden},
		{"localhost", http.StatusForbidden},
		{"127.0.0.2:8080", http.StatusForbidden},
		{"192.0.2.10:8080", http.StatusForbidden},
		{"", http.StatusForbidden},
	} {
		// every method is checked: a rebinding page must not read either
		for _, method := range []string{"GET", "POST"} {
			w := send(r, method, tc.host, nil)
			if w.Code != tc.want {
				t.Errorf("%s with Host %q: got %d, want %d", method, tc.host, w.Code, tc.want)
			}
			if tc.want == http.StatusForbidden && !strings.Contains(w.Body.String(), `"code":"host_not_allowed"`) {
				t.Errorf("%s with Host %q: body %q", method, tc.host, w.Body.String())
			}
		}
	}
}

func TestAllowedHosts_PanicsWithoutHosts(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("an empty allow-list was accepted")
		}
	}()
	httpapi.AllowedHosts()
}

func TestLoopbackHosts(t *testing.T) {
	if got := strings.Join(httpapi.LoopbackHosts("8080"), " "); got != "localhost:8080 127.0.0.1:8080 [::1]:8080" {
		t.Errorf("port 8080: %q", got)
	}
	// a browser leaves the default port out of Host
	for _, port := range []string{"80", "443"} {
		got := strings.Join(httpapi.LoopbackHosts(port), " ")
		if !strings.HasSuffix(got, " localhost 127.0.0.1 [::1]") {
			t.Errorf("port %s: %q, want the bare names too", port, got)
		}
	}
}

func TestLoopbackHosts_PanicsWithoutARealPort(t *testing.T) {
	for _, port := range []string{"", "0"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("port %q was accepted", port)
				}
			}()
			httpapi.LoopbackHosts(port)
		}()
	}
}

func TestSameOrigin(t *testing.T) {
	r := guardedRouter(httpapi.SameOrigin())
	const host = "localhost:8080"

	for _, tc := range []struct {
		name   string
		method string
		header map[string]string
		want   int
	}{
		{"a form on the same origin", "POST", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://localhost:8080"}, http.StatusOK},
		{"typed into the address bar", "POST", map[string]string{"Sec-Fetch-Site": "none"}, http.StatusOK},
		{"curl or another service: no browser headers", "POST", nil, http.StatusOK},
		{"an old browser, same origin by the Origin header", "POST", map[string]string{"Origin": "http://localhost:8080"}, http.StatusOK},

		{"a form on another site", "POST", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example.net"}, http.StatusForbidden},
		{"another port on the same machine", "POST", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "http://localhost:3000"}, http.StatusForbidden},
		{"an old browser, another site", "POST", map[string]string{"Origin": "https://evil.example.net"}, http.StatusForbidden},
		{"an old browser, another port", "POST", map[string]string{"Origin": "http://localhost:3000"}, http.StatusForbidden},
		{"a sandboxed frame or a file", "POST", map[string]string{"Origin": "null"}, http.StatusForbidden},
		{"any state-changing method", "DELETE", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},

		{"a cross-site GET is a link and passes", "GET", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example.net"}, http.StatusOK},
	} {
		w := send(r, tc.method, host, tc.header)
		if w.Code != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, w.Code, tc.want)
		}
		if tc.want == http.StatusForbidden && !strings.Contains(w.Body.String(), `"code":"cross_origin_request"`) {
			t.Errorf("%s: body %q", tc.name, w.Body.String())
		}
	}
}

// The two together are the guard of a local tool without a login: a
// rebinding page is same-origin to the browser, so only Host gives it away.
func TestAllowedHostsWithSameOrigin_Rebinding(t *testing.T) {
	r := guardedRouter(httpapi.AllowedHosts(httpapi.LoopbackHosts("8080")...), httpapi.SameOrigin())

	rebound := map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://evil.example.net:8080"}
	for _, method := range []string{"GET", "POST"} {
		if w := send(r, method, "evil.example.net:8080", rebound); w.Code != http.StatusForbidden {
			t.Errorf("%s from a rebinding page: got %d", method, w.Code)
		}
	}
	if w := send(r, "POST", "localhost:8080", map[string]string{"Sec-Fetch-Site": "same-origin"}); w.Code != http.StatusOK {
		t.Errorf("the tool's own form: got %d", w.Code)
	}
}

// The router options put the guards in the standard chain, so they cover
// every route. The same middleware given to r.Use after a route is
// registered would not cover that route.
func TestNewRouter_GuardOptionsCoverEveryRoute(t *testing.T) {
	r := httpapi.NewRouter(
		httpapi.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		httpapi.WithAllowedHosts(httpapi.LoopbackHosts("8080")...),
		httpapi.WithSameOrigin(),
	)
	ok := func(c *gin.Context) { c.String(http.StatusOK, "ok") }
	r.GET("/", ok)
	r.POST("/", ok)
	r.Group("/api").POST("/", ok)

	if w := send(r, "POST", "localhost:8080", map[string]string{"Sec-Fetch-Site": "same-origin"}); w.Code != http.StatusOK {
		t.Errorf("the tool's own form: got %d", w.Code)
	}
	if w := send(r, "GET", "evil.example.net:8080", nil); w.Code != http.StatusForbidden {
		t.Errorf("a rebinding page reading: got %d", w.Code)
	}
	if w := send(r, "POST", "localhost:8080", map[string]string{"Sec-Fetch-Site": "cross-site"}); w.Code != http.StatusForbidden {
		t.Errorf("a cross-site form: got %d", w.Code)
	}

	for _, path := range []string{"/api/", "/no-such-route"} {
		req := httptest.NewRequest("POST", path, nil)
		req.Host = "evil.example.net:8080"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "host_not_allowed") {
			t.Errorf("%s from a rebinding page: got %d %q", path, w.Code, w.Body.String())
		}
	}
}

func TestNewRouter_AllowedHostsOptionPanicsWithoutHosts(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("an empty allow-list was accepted")
		}
	}()
	httpapi.NewRouter(httpapi.WithAllowedHosts())
}

func TestCheckLoopbackListen(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8080", "127.0.0.2:0", "localhost:8080", "LOCALHOST:8080", "[::1]:8080"} {
		if err := httpapi.CheckLoopbackListen(addr); err != nil {
			t.Errorf("%q: %v", addr, err)
		}
	}
	for _, addr := range []string{":8080", "0.0.0.0:8080", "[::]:8080", "192.0.2.10:8080", "example.net:8080", "127.0.0.1", ""} {
		if err := httpapi.CheckLoopbackListen(addr); err == nil {
			t.Errorf("%q was accepted", addr)
		}
	}
}
