package httpapi

import (
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// AllowedHosts answers 403 "host_not_allowed" to any request whose Host
// header is not one of hosts. Each is written the way a browser sends it:
// "tool.example.net", "localhost:8080", "[::1]:8080", without the port only
// when it is the scheme's default. Letter case doesn't matter.
//
// This is the defence against DNS rebinding. A page on another site can
// point its own name at 127.0.0.1 or a private address, and the browser
// then treats the service as that page's origin: it may read every answer
// and send any request. Such a request still carries the attacker's name
// in Host, which is how it is told apart. A service the browser reaches
// without a login needs this on every route, GET included:
//
//	r := httpapi.NewRouter(
//		httpapi.WithAllowedHosts(httpapi.LoopbackHosts(port)...),
//		httpapi.WithSameOrigin(),
//	)
//
// Use the router option, not r.Use and not a group: the check has to cover
// every route, and gin gives a middleware only to the routes and groups
// registered after the Use call, so a late r.Use leaves the earlier routes
// open without any sign of it.
//
// It panics without hosts: a list that allows nothing is a wiring mistake.
func AllowedHosts(hosts ...string) gin.HandlerFunc {
	if len(hosts) == 0 {
		panic("httpapi: AllowedHosts needs at least one host")
	}
	allowed := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		allowed[strings.ToLower(h)] = true
	}
	return func(c *gin.Context) {
		if !allowed[strings.ToLower(c.Request.Host)] {
			Fail(c, Forbidden("host_not_allowed"))
			return
		}
		c.Next()
	}
}

// SameOrigin answers 403 "cross_origin_request" to a state-changing request
// (any method but GET, HEAD and OPTIONS) that a browser sent from another
// origin. It is the defence against cross-site request forgery that needs
// no token and no session, so it also covers a service without a login,
// where there is no cookie for SameSite to protect.
//
// The check is net/http's CrossOriginProtection: the browser's
// Sec-Fetch-Site header, or for a browser without it the Origin header
// compared with Host. A request with neither passes: it comes from curl,
// from another service, or from a browser too old to send them, and every
// current browser sends Sec-Fetch-Site on a cross-site request. Safe methods always
// pass, so a GET handler must not change state, and a WebSocket endpoint
// (a GET that browsers allow across origins) needs its own Origin check.
//
// For the whole router use WithSameOrigin. As a middleware it covers only
// the routes registered after it, which suits a group of cookie-
// authenticated routes on a router that also serves other origins.
func SameOrigin() gin.HandlerFunc {
	protection := http.NewCrossOriginProtection()
	return func(c *gin.Context) {
		if err := protection.Check(c.Request); err != nil {
			Fail(c, NewError(http.StatusForbidden, "cross_origin_request", err))
			return
		}
		c.Next()
	}
}

// LoopbackHosts returns the Host values a browser on this machine sends to
// a service listening on port: localhost, 127.0.0.1 and [::1] with the
// port, and without it for port 80 or 443. It is the AllowedHosts list for
// a local tool. A tool reached under another name or another 127.0.0.0/8
// address adds that host to the list itself.
//
// It panics on an empty port and on "0": no browser sends those, so the
// list would refuse every request. A tool listening on port 0 passes the
// port its listener got.
func LoopbackHosts(port string) []string {
	if port == "" || port == "0" {
		panic(fmt.Sprintf("httpapi: LoopbackHosts needs the port the service listens on, got %q", port))
	}
	names := []string{"localhost", "127.0.0.1", "[::1]"}
	hosts := make([]string, 0, 2*len(names))
	for _, name := range names {
		hosts = append(hosts, name+":"+port)
	}
	if port == "80" || port == "443" {
		hosts = append(hosts, names...)
	}
	return hosts
}

// CheckLoopbackListen returns an error unless addr ("host:port") listens on
// this machine only: localhost, or an address in 127.0.0.0/8 or ::1. An
// empty host and the wildcards 0.0.0.0 and :: listen on every interface and
// are refused. Call it at startup in a service that has no login:
//
//	if err := httpapi.CheckLoopbackListen(cfg.HTTPAddr); err != nil {
//		return err
//	}
func CheckLoopbackListen(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("httpapi: listen address %q: %w", addr, err)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("httpapi: listen address %q is not loopback (want localhost, 127.0.0.0/8 or ::1)", addr)
}
