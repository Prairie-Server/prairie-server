package tasks

import (
	"context"
	"testing"

	livetv "github.com/prairie-server/prairie-server/internal/livetvlegacy"
	"github.com/prairie-server/prairie-server/internal/taskmanager"
)

func TestScanLiveTVTunersTask(t *testing.T) {
	task := NewScanLiveTVTunersTask(nil)
	if run, err := task.ShouldRun(context.Background()); run || err != nil {
		t.Fatalf("ShouldRun without a service = %v, %v", run, err)
	}
	triggers := task.DefaultTriggers()
	if task.Key() != "scan_livetv_tuners" || len(triggers) != 1 || triggers[0].Type != taskmanager.TriggerTypeInterval || triggers[0].IntervalMs <= 0 {
		t.Fatalf("task = %q %+v, want one interval trigger", task.Key(), triggers)
	}
	store := &tunerListStore{}
	task = NewScanLiveTVTunersTask(livetv.NewServiceWithStore(store))
	if run, err := task.ShouldRun(context.Background()); run || err != nil {
		t.Fatalf("ShouldRun without tuners = %v, %v", run, err)
	}
	store.tuners = []livetv.Tuner{{ID: "t-1"}}
	if run, err := task.ShouldRun(context.Background()); !run || err != nil {
		t.Fatalf("ShouldRun with a tuner = %v, %v", run, err)
	}
}

type tunerListStore struct {
	livetv.Store
	tuners []livetv.Tuner
}

func (s *tunerListStore) ListTuners(context.Context) ([]livetv.Tuner, error) { return s.tuners, nil }
