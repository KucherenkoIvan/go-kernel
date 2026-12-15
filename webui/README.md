# webui

The HTML presentation kit for Gin: server-rendered pages and htmx fragments over embedded templates, coexisting with `httpapi`'s JSON contract. For the Go+htmx single-binary web stack — no node toolchain.

- `NewRenderer(fs)` — parses `layouts/` + `partials/` + `pages/` from an embed.FS; `Render` (full page through the layout, buffered) and `RenderFragment` (a named partial — the htmx response shape)
- `shell.Extend(featureFS)` — a renderer per feature: the shell's layout, partials and functions plus the pages and partials in the feature's own folder; a page or shared template defined twice is an error at startup that names both files
- `ErrorPages(renderer, page, ...)` — group-scoped middleware rendering failures as HTML pages with the same precedence as the JSON side (`HTTPError` → its status, domain errors → 400 or `WithErrorStatus`, everything else masked as 500); the template gets `ErrorPageData{Status, Code, Details, RequestID}`; `/api` keeps JSON untouched
- A failed htmx action keeps its status and gets the `WithErrorFragment(fragment, target)` partial in a message slot, or without one the error page in place of the body
- `NewAssets(fs, "/static")` — embedded assets (vendored htmx, css) under URLs that carry a content hash: `{{asset "app.css"}}` in templates via `WithAssets` (`assets.URL` in Go), `assets.Mount(r)` to serve them; a versioned URL is cached for good, anything else revalidates against an `ETag`; text files go out brotli- or gzip-compressed, compressed once on first request; `WithMinify()` serves CSS and JS minified. `Static` is deprecated: its URLs outlive an upgrade by an hour
- `WantsFragment(c)` — the fragment-vs-page decision: an htmx request, except the two that need the page (history restore, `hx-boost`); `IsHTMX(c)` only says the request came from htmx
- `Redirect(c, location)` — a redirect htmx can actually follow
- `{{htmxConfig}}` in the layout's head — the htmx 2 settings the kit relies on: Back and Forward load the page from the server, and 4xx/5xx answers are swapped instead of dropped
- Every rendered answer carries `Vary` for the htmx request headers, so a cache never hands a fragment to a request for the page

```go
assets, _ := webui.NewAssets(assetsFS, "/static")
renderer, _ := webui.NewRenderer(templatesFS, webui.WithAssets(assets))
assets.Mount(r)

web := r.Group("/", webui.ErrorPages(renderer, "error"))
web.GET("/items", func(c *gin.Context) {
	items, err := listQuery.Execute(c.Request.Context())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	renderer.Render(c, http.StatusOK, "items", gin.H{"Items": items})
})
```

Presentation is an adapter: templates render **read-models, never aggregates**.

Guide: [docs/guides/webui.md](../docs/guides/webui.md)
