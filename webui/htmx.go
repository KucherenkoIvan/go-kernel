package webui

import (
	"html/template"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	headerHXRequest        = "HX-Request"
	headerHXHistoryRestore = "HX-History-Restore-Request"
	headerHXBoosted        = "HX-Boosted"
)

// IsHTMX reports whether the request came from htmx. It is not the
// fragment-vs-page decision: htmx also asks for full pages (see
// WantsFragment).
func IsHTMX(c *gin.Context) bool {
	return c.GetHeader(headerHXRequest) == "true"
}

// WantsFragment is the fragment-vs-full-page decision:
//
//	if webui.WantsFragment(c) {
//		renderer.RenderFragment(c, http.StatusOK, "item_list", items)
//		return
//	}
//	renderer.Render(c, http.StatusOK, "items", data)
//
// It is true for an htmx request, except the two that carry HX-Request and
// still need the full page, because htmx puts their answer in place of the
// whole body: the one htmx sends on Back or Forward when it has no snapshot
// of the page, and a navigation through hx-boost.
func WantsFragment(c *gin.Context) bool {
	return IsHTMX(c) &&
		c.GetHeader(headerHXHistoryRestore) != "true" &&
		c.GetHeader(headerHXBoosted) != "true"
}

// Redirect sends the client to location the way it can actually follow:
// htmx requests get an HX-Redirect header (a 3xx would be swallowed by the
// fragment swap), plain requests get a 303 See Other.
func Redirect(c *gin.Context, location string) {
	varyOnHTMX(c)
	if IsHTMX(c) {
		c.Header("HX-Redirect", location)
		c.Status(http.StatusNoContent)
		return
	}
	c.Redirect(http.StatusSeeOther, location)
}

// varyOnHTMX tells caches that the answer depends on the htmx request
// headers. One URL answers with a page or with a fragment, and without Vary
// a browser can show the cached fragment as the whole page on Back.
func varyOnHTMX(c *gin.Context) {
	h := c.Writer.Header()
	var have []string
	for _, line := range h.Values("Vary") {
		for name := range strings.SplitSeq(line, ",") {
			have = append(have, http.CanonicalHeaderKey(strings.TrimSpace(name)))
		}
	}
	for _, name := range []string{headerHXRequest, headerHXHistoryRestore, headerHXBoosted} {
		if !slices.Contains(have, http.CanonicalHeaderKey(name)) {
			h.Add("Vary", name)
		}
	}
}

// htmxConfigMeta sets the two htmx 2 defaults that a server-rendered app
// has to change. historyCacheSize 0: htmx keeps no page snapshots, so Back
// and Forward ask the server and never show a page from before an edit.
// responseHandling: htmx swaps 4xx and 5xx answers too, where by default it
// drops them and a refused action shows the user nothing.
const htmxConfigMeta = `<meta name="htmx-config" content='{"historyCacheSize":0,"responseHandling":[{"code":"204","swap":false},{"code":"[23]..","swap":true},{"code":"[45]..","swap":true,"error":true}]}'>`

// HTMXConfig returns the htmx-config meta tag for the layout's head, before
// the htmx script. Every renderer has it as the template function
// htmxConfig:
//
//	<head>{{htmxConfig}}<script src="{{asset "htmx.min.js"}}"></script></head>
//
// It makes htmx 2 ask the server on Back and Forward instead of restoring
// its own snapshot, and swap error answers instead of dropping them.
// ErrorPages relies on the second. An app that writes its own htmx-config
// tag has to keep both settings.
func HTMXConfig() template.HTML {
	return htmxConfigMeta
}
