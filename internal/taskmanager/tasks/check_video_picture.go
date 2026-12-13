package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/picturecheck"
	"github.com/prairie-server/prairie-server/internal/taskmanager"
)

// checkVideoPictureAdvisoryLock spells "PRAIRPIC".
const checkVideoPictureAdvisoryLock int64 = 0x5052414952504943

// PictureChecker samples video files and records whether their picture is
// broken.
type PictureChecker interface {
	Run(ctx context.Context, full bool, progress func(result picturecheck.Result, percent float64)) (picturecheck.Result, error)
}

// CheckVideoPictureTask finds video files whose picture is visibly broken,
// such as one that plays as solid green because a bad encode zeroed its
// chroma. It samples three frames of each file once, and again only when the
// file changes on disk.
//
// Scheduled runs (startup and hourly) cover files added or reprobed in the
// last few days, so a newly imported or re-encoded file is checked within
// the hour. A manual run checks the whole library. Every API process runs the
// task manager, so an advisory lock keeps one pass reading media across the
// cluster.
type CheckVideoPictureTask struct {
	checker PictureChecker
	lock    clusterLock
}

func NewCheckVideoPictureTask(pool *pgxpool.Pool, checker PictureChecker) *CheckVideoPictureTask {
	task := &CheckVideoPictureTask{checker: checker}
	if pool != nil {
		task.lock = advisoryClusterLock{pool: pool, key: checkVideoPictureAdvisoryLock, name: "video picture check"}
	}
	return task
}

func (t *CheckVideoPictureTask) Key() string  { return "check_video_picture" }
func (t *CheckVideoPictureTask) Name() string { return "Check Video Picture" }
func (t *CheckVideoPictureTask) Description() string {
	return "Samples a few frames of each new or changed video to find files whose picture is broken, such as solid green or magenta. Run it manually to check the whole library."
}
func (t *CheckVideoPictureTask) Category() taskmanager.TaskCategory {
	return taskmanager.TaskCategoryLibrary
}
func (t *CheckVideoPictureTask) IsHidden() bool { return false }
func (t *CheckVideoPictureTask) DefaultTriggers() []taskmanager.TriggerConfig {
	return []taskmanager.TriggerConfig{
		{Type: taskmanager.TriggerTypeStartup},
		{Type: taskmanager.TriggerTypeInterval, IntervalMs: int64(time.Hour / time.Millisecond)},
	}
}

func (t *CheckVideoPictureTask) Execute(ctx context.Context, progress taskmanager.ProgressReporter) error {
	if t == nil || t.checker == nil {
		progress.Report(100, "Video picture check is not configured")
		return nil
	}
	if t.lock != nil {
		release, acquired, err := t.lock.TryAcquire(ctx)
		if err != nil {
			return fmt.Errorf("claiming video picture check: %w", err)
		}
		if !acquired {
			progress.Report(100, "Another server is checking video pictures")
			return nil
		}
		defer release()
	}

	full := taskmanager.StartedManually(ctx)
	progress.Report(0, "Sampling video frames")
	result, err := t.checker.Run(ctx, full, func(r picturecheck.Result, percent float64) {
		progress.Report(percent, checkVideoPictureMessage(r))
	})
	data, _ := json.Marshal(result)
	progress.SetResultData(data)
	if err != nil {
		return fmt.Errorf("checking video pictures: %w", err)
	}
	progress.Report(100, checkVideoPictureMessage(result))
	return nil
}

func checkVideoPictureMessage(r picturecheck.Result) string {
	return fmt.Sprintf("Checked %d videos, found %d with a broken picture", r.Checked, r.Broken)
}
