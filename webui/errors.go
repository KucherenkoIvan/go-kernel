package webui

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/KucherenkoIvan/go-kernel/requestid"
)

// ErrorPageData is what the error page template receives.
type ErrorPageData struct {
	Status int
	Code   string
	// Details are a domain error's own (ddd.DomainErrorDetails); nil for
	// every other error.
	Details   map[string]string
	RequestID string
}

type errorPagesConfig struct {
	logger        *slog.Logger
	errorStatuses map[string]int
	fragment      string
	target        string
}

// ErrorPagesOption customizes ErrorPages.
type ErrorPagesOption func(*errorPagesConfig)

// WithErrorStatus maps a domain error code to an HTTP status — the HTML
// twin of httpapi.WithErrorStatus. Unmapped domain errors default to 400.
func WithErrorStatus(domainCode string, status int) ErrorPagesOption {
	return func(c *errorPagesConfig) { c.errorStatuses[domainCode] = status }
}

// WithLogger sets the logger for handler errors. Defaults to slog.Default().
func WithLogger(logger *slog.Logger) ErrorPagesOption {
	return func(c *errorPagesConfig) { c.logger = logger }
}

// WithErrorFragment makes ErrorPages answer an htmx action with the partial
// named fragment instead of the whole error page. It gets the same
// ErrorPageData. target is the CSS selector of the element that shows it,
// typically a message slot in the layout:
//
//	webui.WithErrorFragment("error_line", "#error")
//
// The slot's content is replaced whatever hx-target and hx-swap the failed
// request had. An empty target leaves the fragment to the request's own
// target and swap. The fragment's root has to be an element: text outside
// one is dropped. It panics on an empty fragment.
func WithErrorFragment(fragment, target string) ErrorPagesOption {
	if fragment == "" {
		panic("webui: WithErrorFragment needs a fragment name")
	}
	return func(c *errorPagesConfig) { c.fragment, c.target = fragment, target }
}

// wholeAnswer is the HX-Reselect value for an error answer: every top-level
// element of it. Without the header an hx-select that the failed element
// has or inherits picks its own selector out of the error answer, finds
// nothing, and the user sees no error. The selector takes elements only,
// which is why an error fragment has to have an element as its root.
const wholeAnswer = ":not(* *)"

// ErrorPages renders failures recorded via httpapi.Fail as an HTML page
// instead of the JSON contract. Scope it to the HTML route group — it writes
// the response first, so httpapi's global JSON middleware skips those
// requests while /api keeps its contract untouched:
//
//	web := r.Group("/", webui.ErrorPages(renderer, "error"))
//
// The same precedence as the JSON side: *httpapi.HTTPError → its status,
// ddd domain error → 400 (or the mapping), anything else → masked 500.
//
// A failed htmx action (WantsFragment) keeps that status and gets the
// WithErrorFragment partial, or without one the whole error page in place
// of the body. htmx 2 drops 4xx and 5xx answers unless its config says to
// swap them, so the layout needs {{htmxConfig}} (see NewRenderer) for the
// user to see either.
//
// It panics when r has no such page or no such error fragment: a mistyped
// name would otherwise turn every failure into a masked 500.
func ErrorPages(r *Renderer, page string, opts ...ErrorPagesOption) gin.HandlerFunc {
	cfg := &errorPagesConfig{
		logger:        slog.Default(),
		errorStatuses: map[string]int{},
	}
	for _, opt := range opts {
		opt(cfg)
	}
	if !r.hasPage(page) {
		panic(fmt.Sprintf("webui: ErrorPages: unknown page %q", page))
	}
	if cfg.fragment != "" && !r.hasFragment(cfg.fragment) {
		panic(fmt.Sprintf("webui: ErrorPages: unknown fragment %q", cfg.fragment))
	}

	return func(c *gin.Context) {
		c.Next()

		if len(c.Errors) == 0 || c.Writer.Written() {
			return
		}
		err := c.Errors.Last().Err
		log := cfg.logger.With(
			"method", c.Request.Method,
			"path", c.FullPath(),
			"requestId", requestid.From(c.Request.Context()),
		)

		status, code := http.StatusInternalServerError, "internal_error"
		var details map[string]string
		var httpErr *httpapi.HTTPError
		if errors.As(err, &httpErr) {
			status, code = httpErr.Status, httpErr.Code
			log.Debug("http error", "code", code)
		} else if domainCode, ok := ddd.DomainErrorCode(err); ok {
			code, status = domainCode, http.StatusBadRequest
			if s, ok := cfg.errorStatuses[code]; ok {
				status = s
			}
			if details = ddd.DomainErrorDetails(err); details != nil {
				log.Debug("domain error", "code", code, "details", details)
			} else {
				log.Debug("domain error", "code", code)
			}
		} else {
			log.Error("handler error", "error", err)
		}

		data := ErrorPageData{
			Status:    status,
			Code:      code,
			Details:   details,
			RequestID: requestid.From(c.Request.Context()),
		}
		if !WantsFragment(c) {
			r.Render(c, status, page, data)
			return
		}
		target := cfg.target
		if cfg.fragment == "" {
			target = "body"
		}
		if target != "" {
			c.Header("HX-Retarget", target)
			c.Header("HX-Reswap", "innerHTML")
		}
		c.Header("HX-Reselect", wholeAnswer)
		if cfg.fragment == "" {
			r.Render(c, status, page, data)
		} else {
			r.RenderFragment(c, status, cfg.fragment, data)
		}
		if !c.Writer.Written() {
			// the render failed and the JSON middleware answers instead:
			// htmx must not put that answer anywhere on the page
			c.Writer.Header().Del("HX-Retarget")
			c.Writer.Header().Del("HX-Reselect")
			c.Writer.Header().Set("HX-Reswap", "none")
		}
	}
}
