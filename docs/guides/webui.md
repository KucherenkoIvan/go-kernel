# Web UI (server-rendered HTML + htmx)

The single-binary web stack: Go templates rendered from read-models, htmx for interactivity — one static executable, no node toolchain. Package readme: [`webui/README.md`](../../webui/README.md).

The guide assumes htmx 2, vendored into the app's static files.

## Where the web UI sits in the architecture

A server-rendered UI is a **presentation adapter** — `features/<feature>/adapters/web/`, the same altitude as `adapters/rest/`, calling the same queries and commands. The rules carry over verbatim:

- Templates render **read-models, never aggregates**.
- `gin.Context` and templates stay inside the adapter; use-cases see `context.Context` + typed arguments.
- Failures go through `httpapi.Fail` — the error *page* is middleware's job, like the JSON contract on `/api`.

## Template layout

Three kinds of files:

```
layouts/base.html    # the shell: defines "base", renders {{block "content" .}}
partials/*.html      # fragments, also served standalone to htmx
pages/*.html         # one page per file; defines "content" (+ optional "title" etc.)
```

Each page is parsed as its own template set (layouts + partials + the page), so every page can define `content` without collisions. `Render` executes through `base`, or the page file on its own when there are no layouts. Output is buffered, so a template error becomes a proper error response, never a half-written page.

A name shared by all pages has one definition. Two layout or partial files that define the same template fail `NewRenderer` with an error naming both, where `html/template` would silently keep the last one. Pages are exempt: overriding a layout's block is what a page does.

### A small app: one directory

```go
//go:embed web
var webFS embed.FS

templates, _ := fs.Sub(webFS, "web")
// assets: see "Static assets" below; webui.WithFuncs(...) adds more template funcs
renderer, err := webui.NewRenderer(templates, webui.WithAssets(assets))
```

### An app with features: a shell and one folder per feature

The architecture gives each feature its own folder, templates included. The shell (the layout, the error page, the partials every page uses) is shared infrastructure: it lives under `shared/infra/`, which adapters and `cmd` may import, and is one renderer. Each feature extends it with its own pages and partials:

```
internal/shared/infra/web/templates/
  layouts/base.html
  partials/error_line.html
  pages/error.html
internal/features/orders/adapters/web/templates/
  partials/order_list.html
  pages/orders.html
```

```go
// shared/infra/web: built once in the composition root
shell, err := webui.NewRenderer(shellTemplates, webui.WithAssets(assets))

// features/orders/adapters/web: the feature's own renderer
pages, err := shell.Extend(ordersTemplates) // opts add template funcs for this feature only
```

`Extend` returns a new renderer and leaves the shell alone. The feature's pages render inside the shell's layout and can use the shell's partials and functions. Layouts stay with the shell: `layouts/*.html` in a feature is an error. Two features can each have a partial named `list`, because neither sees the other's. A feature page named like one of the shell's (`error`), or a feature partial that defines a template the shell already defines, fails `Extend` with an error naming both files.

The shell's own renderer is the one `ErrorPages` gets.

## Static assets

```go
//go:embed static
var staticFS embed.FS

static, _ := fs.Sub(staticFS, "static")
assets, err := webui.NewAssets(static, "/static") // hashes every file once: the tree must not change while the app runs
renderer, err := webui.NewRenderer(templates, webui.WithAssets(assets))
assets.Mount(r) // on the router itself, not on a group with a path
```

```html
<link rel="stylesheet" href="{{asset "app.css"}}">
<script src="{{asset "htmx.min.js"}}"></script>
```

`{{asset "app.css"}}` is `/static/app.css?v=<hash of the file>`; Go code gets the same URL from `assets.URL("app.css")`. The URL changes when the file does, so after an upgrade a browser never runs the new HTML against the CSS and JS of the previous build. With htmx that matters more than a stale stylesheet: new markup that relies on new JS fails without an error.

- A versioned URL is served with `Cache-Control: public, max-age=31536000, immutable`.
- A file asked for without its current hash, such as a font named inside a stylesheet, is served with `no-cache` and an `ETag`. The browser revalidates each time and gets a 304 until the file changes.
- An unknown name in `{{asset}}` fails the render, so a typo shows up on the first request instead of as a missing file.
- Only files are served. A directory path answers 404, not a listing of the embedded tree.
- `Mount` takes the router itself. On a group with a path of its own it panics, because the files would be served under URLs that `{{asset}}` doesn't produce.
- Text files of `httpapi.CompressMinSize` (1 KiB) or more (CSS, JavaScript, SVG, JSON, XML, HTML, source maps, plain text) go out compressed to a browser that accepts it: brotli, else gzip. Each file is compressed once, on its first request, and the result kept, so startup costs nothing and no request compresses twice. Brotli runs at level 9: level 11 is a few percent smaller and about twenty times slower, on the request that waits for it. Each coding has its own `ETag`, and a range request gets a range of the file as written, never of compressed bytes. Fonts and images go out as they are. With `httpapi.WithCompression()` on the router the assets keep their own codings; the middleware passes them through.
- `webui.NewAssets(static, "/static", webui.WithMinify())` serves CSS and JavaScript minified as well. The files in the tree stay readable, the URL hash is of the file as written, and `*.min.js`, `*.min.css` and files the minifier can't parse are served as written. Minifying saves about a quarter of the compressed size of hand-written CSS and JS; leave it off while debugging in the browser.

`webui.Static` is deprecated: it serves unversioned URLs with an hour of caching.

## The layout's head

```html
{{define "base"}}<!doctype html>
<html>
<head>
  <title>{{block "title" .}}app{{end}}</title>
  {{htmxConfig}}
  <script src="{{asset "htmx.min.js"}}"></script>
</head>
<body>
  <div id="error"></div>
  <main>{{block "content" .}}{{end}}</main>
</body>
</html>{{end}}
```

`{{htmxConfig}}` is built into every renderer. It emits the `htmx-config` meta tag with the htmx 2 defaults a server-rendered app has to change:

- `historyCacheSize: 0` and `refreshOnHistoryMiss: true`. See [Back and forward](#back-and-forward).
- `responseHandling` that swaps 4xx and 5xx answers. See [When an action fails](#when-an-action-fails).

An app that writes its own `htmx-config` tag has to keep all three.

## Pages and fragments (the htmx loop)

Full page on navigation, fragment on interaction — one handler can serve both:

```go
web.GET("/items", func(c *gin.Context) {
	items, err := h.list.Execute(c.Request.Context())
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	if webui.WantsFragment(c) { // htmx refresh: just the fragment
		renderer.RenderFragment(c, http.StatusOK, "item_list", items)
		return
	}
	renderer.Render(c, http.StatusOK, "items", gin.H{"Items": items})
})
```

`WantsFragment` is the decision, not `IsHTMX`. htmx sets `HX-Request` on every request it makes, including the two that need the full page: the one that restores a page on Back, and a navigation through `hx-boost`. `IsHTMX` only says who is asking.

`Render`, `RenderFragment` and `Redirect` add `Vary` for the three htmx request headers the decision reads. One URL answers with a page or with a fragment, and without `Vary` a browser can keep the fragment in its cache and show it as the whole page when the user comes back to that URL from another site.

## Back and forward

By default htmx keeps snapshots of the pages it replaced and restores them on Back without asking the server. After an edit the snapshot shows the state from before it. `{{htmxConfig}}` turns the snapshots off and tells htmx to reload instead, so on Back and Forward the browser loads the URL from the server like any other navigation: the current state, or the error page when the URL now fails.

Without `refreshOnHistoryMiss` htmx restores the page with a request of its own:

```
GET /items?item=42
HX-Request: true
HX-History-Restore-Request: true
```

It puts the answer in place of the whole body, so the handler has to send the page. `WantsFragment` is false for this request, which keeps a handler correct under an app's own htmx config too. htmx shows nothing when that request is answered with an error, which is the other reason the kernel's config reloads.

## When an action fails

The status says what happened, for htmx as for any other client:

| Outcome | Status | What the user sees |
|---|---|---|
| Done | 2xx | the fragment, swapped into the request's target |
| Refused, and the user can fix it in the form | 422, or the status the domain code maps to | the form again, with the message at its field: the handler renders it |
| Any other failure passed to `httpapi.Fail` | the error's status | the error fragment in the layout's message slot: `ErrorPages` renders it |

A refusal is never a 200 with an error inside. Tests, logs and callers without htmx read the status.

htmx 2 drops 4xx and 5xx answers unless its config says to swap them. That is why the layout needs `{{htmxConfig}}`: without it a refused action shows the user nothing. htmx still reports those statuses in the browser console and in `htmx:responseError`, and `event.detail.successful` stays false for them.

`ErrorPages` answers a failed htmx action with a partial instead of the whole page:

```go
web := r.Group("/", webui.ErrorPages(shell, "error",
	webui.WithErrorStatus("item_not_found", http.StatusNotFound),
	webui.WithErrorFragment("error_line", "#error"), // the partial, and the slot that shows it
))
```

```html
<!-- partials/error_line.html: gets webui.ErrorPageData -->
{{define "error_line"}}<p class="error">Not done: {{.Code}}</p>{{end}}
```

The fragment replaces the content of `#error` whatever target, swap and `hx-select` the failed request had, so the list the form was aiming at stays as it was. Its root has to be an element: text outside one is dropped. Without `WithErrorFragment`, a failed htmx action gets the whole error page in place of the body, as a plain form post would.

`ErrorPages` panics at startup when the renderer has no such page or fragment.

Answers that don't come from `ErrorPages` are JSON, and with `{{htmxConfig}}` htmx puts them into the page as text. htmx parses every swapped answer as HTML whatever its content type, so this is safe only because the JSON contract escapes `<`, `>` and `&` (gin's `c.JSON`; a test pins it). Don't answer an htmx route with `c.PureJSON` or hand-written JSON that carries user input. Three cases are left: an unknown route (give `r.NoRoute` the middleware, see below), a panic in a handler, and a 403 from the origin guards.

## A worked example: a form, a refusal at its field, a swap

```html
<!-- partials/items.html -->
{{define "item_form"}}<form id="item-form" hx-post="/items" hx-target="#list">
  <input name="name" value="{{.Name}}">
  {{if .NameError}}<span id="name-error">{{.NameError}}</span>{{end}}
  <button>Add</button>
</form>{{end}}

{{define "item_list"}}<ul>{{range .}}<li>{{.}}</li>{{end}}</ul>{{end}}
```

```html
<!-- pages/items.html -->
{{define "content"}}
{{template "item_form" .Form}}
<div id="list">{{template "item_list" .Items}}</div>
{{end}}
```

```go
web.POST("/items", func(c *gin.Context) {
	name := c.PostForm("name")
	err := h.create.Execute(c.Request.Context(), name)

	var taken *domain.ItemNameTakenError
	switch {
	case errors.As(err, &taken): // the user can fix this one: the form again
		h.refused(c, itemForm{Name: name, NameError: "This name is taken."})
	case err != nil: // everything else: the message slot, or the error page
		httpapi.Fail(c, err)
	case webui.WantsFragment(c):
		h.renderList(c) // 200 + "item_list" into #list
	default:
		webui.Redirect(c, "/items")
	}
})

func (h *handlers) refused(c *gin.Context, form itemForm) {
	if !webui.WantsFragment(c) { // no htmx: the page, with the form filled in
		h.renderPage(c, http.StatusUnprocessableEntity, form)
		return
	}
	c.Header("HX-Retarget", "#item-form") // the form, not the list it was aiming at
	c.Header("HX-Reswap", "outerHTML")
	h.pages.RenderFragment(c, http.StatusUnprocessableEntity, "item_form", form)
}
```

The aggregate decides that the name is taken and says so with a domain error. The handler only decides where the user sees it. `webui.Redirect` sends `HX-Redirect` to htmx and a 303 to everyone else.

## Error pages next to the JSON contract

`ErrorPages` is **group-scoped**: it renders HTML for the web routes and writes first, so `httpapi`'s global JSON middleware skips those requests — `/api` keeps its contract with zero configuration.

The error page and the error fragment receive `webui.ErrorPageData{Status, Code, Details, RequestID}` — same information as the JSON body, same masking guarantee (internals are logged, never rendered). `Details` is a domain error's own map (see [ddd](./ddd.md#domain-errors)) and nil for any other error. `html/template` escapes its values like any other data.

An unknown URL is answered by the router, not by the group, so it gets `httpapi`'s JSON `404 not_found`. For an HTML page there, set `r.NoRoute` to the `ErrorPages` middleware followed by a handler that fails with `httpapi.NotFound`.

Known gap, accepted for now: a **panic** in a web handler is recovered by the global chain and produces a JSON 500, not an error page. An htmx action then shows that JSON as text in its target. Rare enough to live with; revisit if it ever matters.

## Security

A web UI is driven by a browser, and a browser sends the app whatever any open page tells it to. Build the router with `httpapi.WithSameOrigin()`, and for a local tool without a login also with `httpapi.WithAllowedHosts`, after `httpapi.CheckLoopbackListen` on the listen address. The [HTTP guide](./http.md#requests-from-a-browser) has the details.

```go
r := httpapi.NewRouter(
	httpapi.WithAllowedHosts(httpapi.LoopbackHosts(port)...),
	httpapi.WithSameOrigin(),
)
```

`SameOrigin` passes GET, so a GET handler must not change state. Forms post.

## Testing

Plain `httptest` against the router, as for JSON handlers:

```go
req := httptest.NewRequest("POST", "/items", strings.NewReader("name=first"))
req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
req.Header.Set("HX-Request", "true") // leave it out to test the full page
w := httptest.NewRecorder()
r.ServeHTTP(w, req)
```

Assert on what the page's behaviour hangs on: the status, element ids, `name` attributes, `hx-*` routes and response headers. Don't assert on visible text unless the text is the behaviour. A redesign rewrites every word and class on the page, and tests tied to them fail without anything being broken.

## Live updates

Server push (htmx's SSE extension over domain events) is deliberately not built yet — it belongs to a future `realtime` package (hub over the `ChannelPublisher`, backpressure, shutdown ordering). Until then, htmx polling (`hx-trigger="every 5s"`) covers most tiny-app needs honestly.

## Anti-patterns

| Anti-pattern | The right way |
|-------------|---------------|
| Templates receiving aggregates | Read-models only — same rule as every transport |
| htmx from a CDN | Vendor the file into `static/` — the binary stays self-contained |
| Hand-rolled error HTML in handlers | `httpapi.Fail` + `ErrorPages` middleware |
| Business logic in template funcs | Funcs format; use-cases decide |
| One giant template set for all pages | Per-page sets (NewRenderer's convention) — blocks stay collision-free |
| Web routes outside the `ErrorPages` group | Users see JSON errors on HTML pages |
| `IsHTMX` to choose between a fragment and the page | `WantsFragment`: htmx asks for the full page when it restores history |
| A layout without `{{htmxConfig}}` | htmx drops 4xx and 5xx answers and restores stale snapshots on Back; put it in the head, before the htmx script |
| An error fragment that is bare text | Give it an element as its root, or htmx drops it |
| A refusal answered with 200 and an error inside | The truthful status; the form fragment for a refusal the user can fix, `httpapi.Fail` for the rest |
| A hard-coded `/static/app.css` in a template | `{{asset "app.css"}}`, or browsers keep the old file after an upgrade |
| One template directory for every feature, or a hand-merged file system | A shell renderer and `shell.Extend(featureFS)` per feature |
| A web UI without `httpapi.WithSameOrigin`, or a local tool without `WithAllowedHosts` | See [Security](#security) |
| A GET route that changes state | POST, PUT, PATCH or DELETE; the origin check passes safe methods |
| Tests that assert on visible text | Ids, `name` attributes, `hx-*` routes and statuses |
