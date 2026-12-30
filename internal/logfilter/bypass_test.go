package logfilter

import (
	"context"
	"log/slog"
	"strings"
	"testing"
)

func TestBypassQuietKeepsQuietedMessage(t *testing.T) {
	h, buf := newCapture()
	h.SetQuiet("metadata")
	l := slog.New(h)

	l.InfoContext(context.Background(), "metadata: dropped")
	l.InfoContext(BypassQuiet(context.Background()), "metadata: kept")

	out := buf.String()
	if strings.Contains(out, "dropped") {
		t.Fatalf("quiet message was logged: %s", out)
	}
	if !strings.Contains(out, "kept") {
		t.Fatalf("bypassed message was dropped: %s", out)
	}
}

func TestWithGroupSharesQuietList(t *testing.T) {
	h, buf := newCapture()
	g := slog.New(h.WithGroup("grp"))
	h.SetQuiet("metadata")

	g.Info("metadata: dropped")
	g.Info("other: shown", "k", "v")

	out := buf.String()
	if strings.Contains(out, "dropped") {
		t.Fatalf("quiet message was logged through group: %s", out)
	}
	if !strings.Contains(out, "grp.k=v") {
		t.Fatalf("group not applied: %s", out)
	}
}
