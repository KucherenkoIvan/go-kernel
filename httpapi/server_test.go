package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
)

func listen(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return lis
}

func TestServe_ListenerAndGracefulStop(t *testing.T) {
	r := httpapi.NewRouter(httpapi.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	r.GET("/ok", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	lis := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- httpapi.Serve(ctx, r, lis) }()

	resp, err := http.Get("http://" + lis.Addr().String() + "/ok")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("graceful stop returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
}

// A handler that outlives the shutdown bound has its connection closed and
// its context cancelled; Serve reports it instead of leaving it running.
func TestServe_ShutdownIsBounded(t *testing.T) {
	httpapi.SetShutdownTimeout(t, 200*time.Millisecond)

	started := make(chan struct{})
	released := make(chan struct{})
	r := httpapi.NewRouter(httpapi.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	r.GET("/slow", func(c *gin.Context) {
		close(started)
		<-c.Request.Context().Done()
		close(released)
	})

	lis := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- httpapi.Serve(ctx, r, lis) }()

	go func() {
		resp, err := http.Get("http://" + lis.Addr().String() + "/slow")
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-started

	cancel()
	select {
	case err := <-served:
		if err == nil || !strings.Contains(err.Error(), "still running") {
			t.Fatalf("Serve returned %v, want the shutdown bound error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return: shutdown is not bounded")
	}
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler's context was not cancelled")
	}
}

func TestRun_ListenError(t *testing.T) {
	lis := listen(t)
	defer func() { _ = lis.Close() }()

	err := httpapi.Run(context.Background(), http.NotFoundHandler(), lis.Addr().String())
	if err == nil || !strings.Contains(err.Error(), "httpapi: listen") {
		t.Fatalf("Run on a busy port returned %v", err)
	}
}
