package tasks

import (
	"context"
	"encoding/json"
	"errors"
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

// claim takes the cluster-wide lock, or succeeds at once without one.
func (t *CheckVideoPictureTask) claim(ctx context.Context) (release func(), acquired bool, err error) {
	if t.lock == nil {
		return func() {}, true, nil
	}
	return t.lock.TryAcquire(ctx)
}

func (t *CheckVideoPictureTask) Execute(ctx context.Context, progress taskmanager.ProgressReporter) error {
	if t == nil || t.checker == nil {
		progress.Report(100, "Video picture check is not configured")
		return nil
	}
	full := taskmanager.StartedManually(ctx)
	release, acquired, err := t.claim(ctx)
	if err != nil {
		return fmt.Errorf("claiming video picture check: %w", err)
	}
	if !acquired {
		// A scheduled pass covers recent files and runs again within the
		// hour, but a manual full pass would not: fail it so the
		// administrator knows to start it again.
		if full {
			return errors.New("another video picture check is running; start the full check again when it finishes")
		}
		progress.Report(100, "Another server is checking video pictures")
		return nil
	}
	defer release()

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
