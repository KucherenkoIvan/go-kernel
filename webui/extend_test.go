package webui_test

import (
	"html/template"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/KucherenkoIvan/go-kernel/webui"
)

func file(content string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(content)} }

func shellTemplates() fstest.MapFS {
	return fstest.MapFS{
		"layouts/base.html":  file(`{{define "base"}}<nav>{{template "nav" .}}</nav><title>{{block "title" .}}app{{end}}</title>{{block "content" .}}{{end}}{{end}}`),
		"partials/nav.html":  file(`{{define "nav"}}{{brand}}{{end}}`),
		"pages/error.html":   file(`{{define "content"}}<h1>{{.Code}}</h1>{{end}}`),
		"pages/welcome.html": file(`{{define "content"}}welcome{{end}}`),
	}
}

func mustShell(t *testing.T) *webui.Renderer {
	t.Helper()
	shell, err := webui.NewRenderer(shellTemplates(), webui.WithFuncs(template.FuncMap{"brand": func() string { return "kit" }}))
	if err != nil {
		t.Fatal(err)
	}
	return shell
}

func render(t *testing.T, renderer *webui.Renderer, page string, fragment bool) (int, string) {
	t.Helper()
	r := httpapi.NewRouter(httpapi.WithLogger(discard()))
	r.GET("/", func(c *gin.Context) {
		if fragment {
			renderer.RenderFragment(c, http.StatusOK, page, nil)
			return
		}
		renderer.Render(c, http.StatusOK, page, nil)
	})
	w := do(r, "GET", "/", nil)
	return w.Code, w.Body.String()
}

func TestExtend_FeaturePagesInsideTheShell(t *testing.T) {
	shell := mustShell(t)
	// the shell has rendered before a feature extends it
	if code, _ := render(t, shell, "welcome", false); code != 200 {
		t.Fatalf("shell page: %d", code)
	}

	orders, err := shell.Extend(fstest.MapFS{
		"partials/list.html": file(`{{define "list"}}<ul>orders</ul>{{end}}`),
		"pages/orders.html":  file(`{{define "title"}}orders{{end}}{{define "content"}}{{template "list" .}}{{end}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	users, err := shell.Extend(fstest.MapFS{
		"partials/list.html": file(`{{define "list"}}<ul>{{count}} users</ul>{{end}}`),
		"pages/users.html":   file(`{{define "content"}}{{template "list" .}}{{end}}`),
	}, webui.WithFuncs(template.FuncMap{"count": func() int { return 3 }}))
	if err != nil {
		t.Fatalf("two features with a partial of the same name: %v", err)
	}

	if _, body := render(t, orders, "orders", false); body != `<nav>kit</nav><title>orders</title><ul>orders</ul>` {
		t.Errorf("orders page: %q", body)
	}
	if _, body := render(t, users, "users", false); body != `<nav>kit</nav><title>app</title><ul>3 users</ul>` {
		t.Errorf("users page: %q", body)
	}
	if _, body := render(t, orders, "list", true); body != `<ul>orders</ul>` {
		t.Errorf("orders fragment: %q", body)
	}
	if _, body := render(t, users, "list", true); body != `<ul>3 users</ul>` {
		t.Errorf("users fragment: %q", body)
	}

	// a feature renders the shell's pages and partials too
	if _, body := render(t, orders, "welcome", false); !strings.Contains(body, "welcome") {
		t.Errorf("shell page through the feature: %q", body)
	}
	if _, body := render(t, orders, "nav", true); body != "kit" {
		t.Errorf("shell partial through the feature: %q", body)
	}

	// and the shell knows nothing of the features
	if code, _ := render(t, shell, "orders", false); code != http.StatusInternalServerError {
		t.Errorf("the shell rendered a feature's page: %d", code)
	}
	if code, _ := render(t, shell, "list", true); code != http.StatusInternalServerError {
		t.Errorf("the shell rendered a feature's partial: %d", code)
	}
}

func TestExtend_PartialsOnly(t *testing.T) {
	feature, err := mustShell(t).Extend(fstest.MapFS{"partials/badge.html": file(`{{define "badge"}}<i>new</i>{{end}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, body := render(t, feature, "badge", true); body != "<i>new</i>" {
		t.Errorf("got %q", body)
	}
}

func TestExtend_Clashes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		feature fstest.MapFS
		want    []string
	}{
		{
			"a page named like the shell's",
			fstest.MapFS{"pages/error.html": file(`{{define "content"}}mine{{end}}`)},
			[]string{`page "error"`, "the extended renderer's pages/error.html", "and pages/error.html"},
		},
		{
			"a partial defining a template the shell's partial defines",
			fstest.MapFS{"partials/menu.html": file(`{{define "nav"}}mine{{end}}`), "pages/p.html": file(`p`)},
			[]string{`template "nav"`, "the extended renderer's partials/nav.html", "partials/menu.html"},
		},
		{
			"a partial defining a block the layout gives a default",
			fstest.MapFS{"partials/title.html": file(`{{define "title"}}mine{{end}}`), "pages/p.html": file(`p`)},
			[]string{`template "title"`, "the extended renderer's layouts/base.html", "partials/title.html"},
		},
		{
			"a layout in a feature",
			fstest.MapFS{"layouts/wide.html": file(`{{define "wide"}}w{{end}}`), "pages/p.html": file(`p`)},
			[]string{"layouts/wide.html", "layouts belong to the renderer being extended"},
		},
		{
			"nothing to add",
			fstest.MapFS{"templates/pages/p.html": file(`p`)},
			[]string{"wrong fs.Sub path"},
		},
	} {
		_, err := mustShell(t).Extend(tc.feature)
		if err == nil {
			t.Errorf("%s: accepted", tc.name)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q doesn't say %q", tc.name, err, want)
			}
		}
	}
}

func TestNewRenderer_SharedTemplateDefinedTwice(t *testing.T) {
	_, err := webui.NewRenderer(fstest.MapFS{
		"partials/a.html": file(`{{define "row"}}a{{end}}`),
		"partials/b.html": file(`{{define "row"}}b{{end}}`),
		"pages/p.html":    file(`{{template "row"}}`),
	})
	if err == nil || !strings.Contains(err.Error(), "partials/a.html") || !strings.Contains(err.Error(), "partials/b.html") {
		t.Fatalf("got %v, want an error naming both files", err)
	}

	// a layout's empty block is a slot, not a definition, so a partial may fill it
	if _, err := webui.NewRenderer(fstest.MapFS{
		"layouts/base.html":   file(`{{define "base"}}{{block "aside" .}}{{end}}{{block "content" .}}{{end}}{{end}}`),
		"partials/aside.html": file(`{{define "aside"}}links{{end}}`),
		"pages/p.html":        file(`{{define "content"}}p{{end}}`),
	}); err != nil {
		t.Fatalf("a partial filling an empty block: %v", err)
	}
}
