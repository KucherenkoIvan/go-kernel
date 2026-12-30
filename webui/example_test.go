package webui_test

import (
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"testing/fstest"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/KucherenkoIvan/go-kernel/webui"
)

// One address answers a browser with the page, and htmx with a part of it.
func Example() {
	// In a program the files are in an embed.FS.
	renderer, err := webui.NewRenderer(fstest.MapFS{
		"layouts/base.html":  {Data: []byte(`{{define "base"}}<html>{{block "content" .}}{{end}}</html>{{end}}`)},
		"partials/list.html": {Data: []byte(`{{define "list"}}<ul>{{range .}}<li>{{.}}</li>{{end}}</ul>{{end}}`)},
		"pages/items.html":   {Data: []byte(`{{define "content"}}<h1>Items</h1>{{template "list" .}}{{end}}`)},
	})
	if err != nil {
		log.Fatal(err)
	}

	gin.SetMode(gin.ReleaseMode)
	r := httpapi.NewRouter()
	r.GET("/items", func(c *gin.Context) {
		items := []string{"tea", "<b>cup</b>"}
		if webui.WantsFragment(c) {
			renderer.RenderFragment(c, http.StatusOK, "list", items)
			return
		}
		renderer.Render(c, http.StatusOK, "items", items)
	})

	for _, htmx := range []string{"", "true"} {
		request := httptest.NewRequest("GET", "/items", nil)
		request.Header.Set("HX-Request", htmx)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, request)
		fmt.Println(w.Body)
	}
	// Output:
	// <html><h1>Items</h1><ul><li>tea</li><li>&lt;b&gt;cup&lt;/b&gt;</li></ul></html>
	// <ul><li>tea</li><li>&lt;b&gt;cup&lt;/b&gt;</li></ul>
}
