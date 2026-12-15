package httpapi

import (
	"bufio"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

// CompressMinSize is the smallest answer worth compressing: below it the
// gzip header and the extra work cost more than the bytes saved.
const CompressMinSize = 1024

var gzipWriters = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
	return w
}}

// Compress gzips an answer when the client accepts gzip and the answer is
// text (HTML, CSS, JavaScript, JSON, SVG, XML, plain text) of at least
// CompressMinSize bytes. Range requests, answers without a body, event
// streams and answers that already carry a Content-Encoding (such as
// webui's assets) go out as they are. Every answer gets
// Vary: Accept-Encoding, merged into its one Vary line.
//
// A gzipped answer's ETag becomes weak (W/"..."): its bytes differ from
// the plain answer's, and If-None-Match compares weakly, so a handler that
// answers conditional requests still answers 304.
func Compress() gin.HandlerFunc {
	return func(c *gin.Context) {
		w := &gzipWriter{
			ResponseWriter: c.Writer,
			allowed:        AcceptsEncoding(c.Request.Header.Get("Accept-Encoding"), "gzip") && c.Request.Header.Get("Range") == "",
		}
		c.Writer = w
		defer func() {
			w.close()
			c.Writer = w.ResponseWriter
		}()
		c.Next()
	}
}

// AcceptsEncoding reports whether an Accept-Encoding header allows coding:
// named with a q above 0, or not named and covered by "*" with a q above 0.
// Names compare without case.
func AcceptsEncoding(header, coding string) bool {
	coding = strings.ToLower(coding)
	star := false
	for _, part := range strings.Split(header, ",") {
		params := strings.Split(part, ";")
		name := strings.ToLower(strings.TrimSpace(params[0]))
		if name != coding && name != "*" {
			continue
		}
		q := 1.0
		for _, p := range params[1:] {
			k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
			if strings.EqualFold(strings.TrimSpace(k), "q") {
				if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = f
				}
			}
		}
		if name == coding {
			return q > 0
		}
		star = q > 0
	}
	return star
}

// AddVary merges names into the header's Vary, as one line without
// repeats; names compare without case.
func AddVary(h http.Header, names ...string) {
	var all []string
	seen := map[string]bool{}
	for _, line := range append(h.Values("Vary"), names...) {
		for _, name := range strings.Split(line, ",") {
			name = strings.TrimSpace(name)
			if key := strings.ToLower(name); name != "" && !seen[key] {
				seen[key] = true
				all = append(all, name)
			}
		}
	}
	if len(all) > 0 {
		h.Set("Vary", strings.Join(all, ", "))
	}
}

func compressible(contentType string) bool {
	mt, _, _ := strings.Cut(contentType, ";")
	mt = strings.TrimSpace(strings.ToLower(mt))
	switch {
	case mt == "text/event-stream":
		return false
	case strings.HasPrefix(mt, "text/"),
		strings.HasSuffix(mt, "+json"), strings.HasSuffix(mt, "+xml"):
		return true
	}
	switch mt {
	case "application/json", "application/javascript", "application/xml", "image/svg+xml":
		return true
	}
	return false
}

// gzipWriter holds the first CompressMinSize bytes back, then either
// starts gzip or passes everything through; until then the headers are
// not sent. Written reports what the handler did, not what went out, so
// the error middleware sees an answer that is only buffered as written.
type gzipWriter struct {
	gin.ResponseWriter
	allowed bool
	status  int
	buf     []byte
	wrote   bool
	decided bool
	gz      *gzip.Writer
}

func (w *gzipWriter) WriteHeader(code int) {
	if !w.decided && code > 0 {
		w.status = code
	}
}

func (w *gzipWriter) WriteHeaderNow() {
	w.wrote = true
	if !w.decided {
		_ = w.decide(true)
	}
}

func (w *gzipWriter) Status() int {
	if w.status != 0 {
		return w.status
	}
	return w.ResponseWriter.Status()
}

func (w *gzipWriter) Written() bool { return w.wrote || w.ResponseWriter.Written() }

func (w *gzipWriter) Size() int {
	if !w.decided && w.wrote {
		return len(w.buf)
	}
	return w.ResponseWriter.Size()
}

func (w *gzipWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *gzipWriter) Write(p []byte) (int, error) {
	w.wrote = true
	if !w.decided {
		w.buf = append(w.buf, p...)
		if w.allowed && len(w.buf) < CompressMinSize {
			return len(p), nil
		}
		if err := w.decide(false); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	if w.gz != nil {
		return w.gz.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

// decide sends the headers and what is buffered, gzipped or not. final is
// true when no more body will come.
func (w *gzipWriter) decide(final bool) error {
	w.decided = true
	h := w.Header()
	AddVary(h, "Accept-Encoding")
	status := w.Status()
	ok := w.allowed && len(w.buf) > 0 && (!final || len(w.buf) >= CompressMinSize) &&
		h.Get("Content-Encoding") == "" && status >= 200 && status != http.StatusNoContent && status != http.StatusNotModified
	if ok {
		ct := h.Get("Content-Type")
		if ct == "" {
			ct = http.DetectContentType(w.buf)
			h.Set("Content-Type", ct)
		}
		ok = compressible(ct)
	}
	buf := w.buf
	w.buf = nil
	if !ok {
		w.ResponseWriter.WriteHeader(status)
		if len(buf) == 0 {
			w.ResponseWriter.WriteHeaderNow()
			return nil
		}
		_, err := w.ResponseWriter.Write(buf)
		return err
	}
	h.Del("Content-Length")
	h.Del("Accept-Ranges")
	h.Set("Content-Encoding", "gzip")
	if etag := h.Get("ETag"); etag != "" && !strings.HasPrefix(etag, "W/") {
		h.Set("ETag", "W/"+etag)
	}
	w.ResponseWriter.WriteHeader(status)
	w.gz = gzipWriters.Get().(*gzip.Writer)
	w.gz.Reset(w.ResponseWriter)
	_, err := w.gz.Write(buf)
	return err
}

func (w *gzipWriter) Flush() {
	if !w.decided {
		_ = w.decide(false)
	}
	if w.gz != nil {
		_ = w.gz.Flush()
	}
	w.ResponseWriter.Flush()
}

func (w *gzipWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.ResponseWriter.Hijack()
}

// Unwrap lets http.ResponseController reach the connection's writer.
func (w *gzipWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// close finishes the answer. One the handler wrote nothing to stays
// uncommitted, with its status passed on, so gin can still write its own
// default body after the chain (405, 404) through the writer Compress
// puts back.
func (w *gzipWriter) close() {
	if !w.decided && !w.wrote {
		AddVary(w.Header(), "Accept-Encoding")
		if w.status != 0 {
			w.ResponseWriter.WriteHeader(w.status)
		}
		return
	}
	if !w.decided {
		_ = w.decide(true)
	}
	if w.gz != nil {
		_ = w.gz.Close()
		w.gz.Reset(io.Discard)
		gzipWriters.Put(w.gz)
		w.gz = nil
	}
}
