package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/subtitles/autofetch"
	"github.com/prairie-server/prairie-server/internal/taskmanager"
)

// downloadMissingSubtitlesAdvisoryLock spells "PRAIRSUB".
const downloadMissingSubtitlesAdvisoryLock int64 = 0x5052414952535542

// MissingSubtitleDownloader does one pass over the subtitles the library lacks.
type MissingSubtitleDownloader interface {
	Run(ctx context.Context, progress func(done, total int)) (autofetch.Result, error)
}

// DownloadMissingSubtitlesTask downloads subtitles for videos that lack one in
// a language the administrator chose. Each pass is capped, newest files first,
// and a video nothing was found for waits longer before each new search. Every
// API process runs the task manager, so an advisory lock keeps one pass
// spending the providers' allowances.
type DownloadMissingSubtitlesTask struct {
	downloader MissingSubtitleDownloader
	lock       clusterLock
}

func NewDownloadMissingSubtitlesTask(pool *pgxpool.Pool, downloader MissingSubtitleDownloader) *DownloadMissingSubtitlesTask {
	task := &DownloadMissingSubtitlesTask{downloader: downloader}
	if pool != nil {
		task.lock = advisoryClusterLock{pool: pool, key: downloadMissingSubtitlesAdvisoryLock, name: "missing subtitle download"}
	}
	return task
}

func (t *DownloadMissingSubtitlesTask) Key() string  { return "download_missing_subtitles" }
func (t *DownloadMissingSubtitlesTask) Name() string { return "Download Missing Subtitles" }
func (t *DownloadMissingSubtitlesTask) Description() string {
	return "Searches your subtitle providers for videos that have no subtitles in the languages you chose, and downloads the best match. Turn it on in the library settings."
}
func (t *DownloadMissingSubtitlesTask) Category() taskmanager.TaskCategory {
	return taskmanager.TaskCategoryLibrary
}
func (t *DownloadMissingSubtitlesTask) IsHidden() bool { return false }
func (t *DownloadMissingSubtitlesTask) DefaultTriggers() []taskmanager.TriggerConfig {
	return []taskmanager.TriggerConfig{
		{Type: taskmanager.TriggerTypeInterval, IntervalMs: int64(6 * time.Hour / time.Millisecond)},
	}
}

// claim takes the cluster-wide lock, or succeeds at once without one.
func (t *DownloadMissingSubtitlesTask) claim(ctx context.Context) (release func(), acquired bool, err error) {
	if t.lock == nil {
		return func() {}, true, nil
	}
	return t.lock.TryAcquire(ctx)
}

func (t *DownloadMissingSubtitlesTask) Execute(ctx context.Context, progress taskmanager.ProgressReporter) error {
	if t == nil || t.downloader == nil {
		progress.Report(100, "Subtitle downloads are not configured")
		return nil
	}
	release, acquired, err := t.claim(ctx)
	if err != nil {
		return fmt.Errorf("claiming missing subtitle download: %w", err)
	}
	if !acquired {
		progress.Report(100, "Another server is downloading missing subtitles")
		return nil
	}
	defer release()

	progress.Report(0, "Looking for videos without subtitles")
	result, err := t.downloader.Run(ctx, func(done, total int) {
		progress.Report(float64(done)*100/float64(max(total, 1)), fmt.Sprintf("Searched %d of %d videos", done, total))
	})
	if errors.Is(err, autofetch.ErrNotConfigured) {
		progress.Report(100, "No subtitle provider is set up")
		return nil
	}
	data, _ := json.Marshal(result)
	progress.SetResultData(data)
	if err != nil {
		return fmt.Errorf("downloading missing subtitles: %w", err)
	}
	progress.Report(100, downloadMissingSubtitlesMessage(result))
	return nil
}

func downloadMissingSubtitlesMessage(r autofetch.Result) string {
	if r.Disabled {
		return "Automatic subtitle downloads are off"
	}
	message := fmt.Sprintf("Downloaded %d subtitles from %d searches", r.Downloaded, r.Searched)
	if r.Transcribing > 0 {
		message += fmt.Sprintf("; making %d from the audio", r.Transcribing)
	}
	if r.Stopped {
		message += "; stopped early because the subtitle providers stopped answering"
	}
	return message
}
