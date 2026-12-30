package rootcheck

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProbeRootsKeepsInputOrder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")
	got := ProbeRoots(context.Background(), []string{dir, missing})
	if len(got) != 2 {
		t.Fatalf("got %d results, want 2", len(got))
	}
	if !got[0].Reachable || got[0].Empty {
		t.Errorf("populated root = %+v, want reachable and non-empty", got[0])
	}
	if got[1].Reachable {
		t.Errorf("missing root = %+v, want unreachable", got[1])
	}
}

func TestProbeManyReportsRemainingRootsNotProbedAfterCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	got := probeMany(ctx, []string{"a", "b"}, time.Second, 1, func(context.Context, string, time.Duration) Result {
		called = true
		return Result{Reachable: true}
	})
	if called {
		t.Fatal("probe ran after the context was cancelled")
	}
	for i, r := range got {
		if r.Reachable || r.ErrorCode != ErrCodeTimeout || r.ErrorMessage != notProbedResult().ErrorMessage {
			t.Errorf("result %d = %+v, want not-probed timeout", i, r)
		}
	}
}

func TestProbeManyWithNoPaths(t *testing.T) {
	t.Parallel()
	if got := probeMany(context.Background(), nil, time.Second, 4, nil); len(got) != 0 {
		t.Fatalf("got %d results, want 0", len(got))
	}
}

func TestProbeDirectoryWithTimeoutListsDirectory(t *testing.T) {
	t.Parallel()
	got := probeDirectoryWithTimeout(context.Background(), t.TempDir(), time.Second, 2*time.Second)
	if !got.result.Reachable || !got.result.Empty {
		t.Fatalf("result = %+v, want reachable and empty", got.result)
	}
}

func TestProbeCoordinatorStopsWaitingWhenContextIsDone(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := newProbeCoordinator[Result]().probe(ctx, "/root", time.Hour, time.Hour,
		func(string, func()) Result {
			<-release
			return Result{Reachable: true}
		},
		func(res Result) Result { return res })
	if got.Reachable || got.ErrorCode != ErrCodeTimeout {
		t.Fatalf("probe = %+v, want timeout", got)
	}
}
