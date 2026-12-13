package webui

import (
	"io/fs"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Static serves embedded assets (vendored htmx, css, images) under
// relativePath with cache headers. Only files are served: a directory path
// answers 404 instead of a listing of the embedded tree, and an index.html
// is not served for its directory.
//
//	//go:embed static
//	var staticFS embed.FS
//
//	sub, _ := fs.Sub(staticFS, "static")
//	webui.Static(r, "/static", sub)
//
// Deprecated: the URLs don't change with the files and are cached for an
// hour, so after an upgrade a browser runs the new HTML against the old CSS
// and JS. Use Assets.
func Static(r gin.IRouter, relativePath string, fsys fs.FS) {
	group := r.Group(relativePath, func(c *gin.Context) {
		c.Header("Cache-Control", "public, max-age=3600")
		c.Next()
	})
	group.StaticFS("/", filesOnly{http.FS(fsys)})
}

// filesOnly hides directories, which http.FileServer would otherwise render
// as a listing.
type filesOnly struct{ http.FileSystem }

func (f filesOnly) Open(name string) (http.File, error) {
	file, err := f.FileSystem.Open(name)
	if err != nil {
		return nil, err
	}
	if info, err := file.Stat(); err != nil || info.IsDir() {
		_ = file.Close()
		return nil, fs.ErrNotExist
	}
	return file, nil
}
