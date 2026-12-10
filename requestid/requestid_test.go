package requestid_test

import (
	"context"
	"strings"
	"testing"

	"github.com/KucherenkoIvan/go-kernel/requestid"
)

func TestWithAndFrom(t *testing.T) {
	ctx := context.Background()
	if requestid.From(ctx) != "" {
		t.Error("empty context should have no request id")
	}
	if got := requestid.From(requestid.With(ctx, "req-1")); got != "req-1" {
		t.Errorf("got %q", got)
	}
}

func TestWithIncoming(t *testing.T) {
	ctx := context.Background()
	if got := requestid.From(requestid.WithIncoming(ctx, "req-42")); got != "req-42" {
		t.Errorf("a well-formed id must be kept, got %q", got)
	}
	for name, id := range map[string]string{
		"empty":        "",
		"too long":     strings.Repeat("a", 129),
		"line break":   "req\n42",
		"space":        "req 42",
		"non-ASCII":    "req-\u00e9",
		"control char": "req\x00",
	} {
		got := requestid.From(requestid.WithIncoming(ctx, id))
		if got == "" || got == id {
			t.Errorf("%s: got %q, want a generated id", name, got)
		}
	}
}

func TestEnsure(t *testing.T) {
	ctx := requestid.With(context.Background(), "req-1")
	if got := requestid.From(requestid.Ensure(ctx)); got != "req-1" {
		t.Errorf("Ensure must keep an existing id, got %q", got)
	}
	if got := requestid.From(requestid.Ensure(context.Background())); got == "" {
		t.Error("Ensure must generate an id when absent")
	}
}
