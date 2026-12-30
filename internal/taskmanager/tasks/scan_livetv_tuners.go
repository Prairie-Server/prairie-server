package tasks

import (
	"context"
	"encoding/json"
	"fmt"

	livetv "github.com/prairie-server/prairie-server/internal/livetvlegacy"
	"github.com/prairie-server/prairie-server/internal/taskmanager"
)

// ScanLiveTVTunersTask rescans tuners so channel changes and new firmware show
// up without someone pressing Rescan.
type ScanLiveTVTunersTask struct {
	service *livetv.Service
}

func NewScanLiveTVTunersTask(service *livetv.Service) *ScanLiveTVTunersTask {
	return &ScanLiveTVTunersTask{service: service}
}

func (t *ScanLiveTVTunersTask) Key() string  { return "scan_livetv_tuners" }
func (t *ScanLiveTVTunersTask) Name() string { return "Rescan Live TV Tuners" }
func (t *ScanLiveTVTunersTask) Description() string {
	return "Refreshes each Live TV tuner's channels, firmware version and available firmware update"
}
func (t *ScanLiveTVTunersTask) Category() taskmanager.TaskCategory {
	return taskmanager.TaskCategoryLibrary
}
func (t *ScanLiveTVTunersTask) IsHidden() bool { return false }

func (t *ScanLiveTVTunersTask) DefaultTriggers() []taskmanager.TriggerConfig {
	return []taskmanager.TriggerConfig{
		{Type: taskmanager.TriggerTypeInterval, IntervalMs: 24 * 60 * 60 * 1000}, // daily
	}
}

func (t *ScanLiveTVTunersTask) ShouldRun(ctx context.Context) (bool, error) {
	if t == nil || t.service == nil {
		return false, nil
	}
	tuners, err := t.service.ListTuners(ctx)
	if err != nil {
		return false, err
	}
	return len(tuners) > 0, nil
}

func (t *ScanLiveTVTunersTask) Execute(ctx context.Context, progress taskmanager.ProgressReporter) error {
	progress.Report(0, "Rescanning Live TV tuners")
	scanned, err := t.service.ScanAllTuners(ctx)
	result, _ := json.Marshal(map[string]int{"tuners_scanned": scanned})
	progress.SetResultData(result)
	if err != nil {
		return fmt.Errorf("livetv tuner rescan: %w", err)
	}
	progress.Report(100, fmt.Sprintf("Live TV tuner rescan complete (%d tuners)", scanned))
	return nil
}
