package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/taskmanager"
	"github.com/prairie-server/prairie-server/internal/trailers"
)

// downloadTrailersAdvisoryLock spells "PRAIRTRL".
const downloadTrailersAdvisoryLock int64 = 0x505241495254524c

// TrailerDownloader does one pass over the trailers the server lacks.
type TrailerDownloader interface {
	Run(ctx context.Context, progress func(done, total int)) (trailers.Result, error)
}

// DownloadTrailersTask downloads trailers for library titles when an
// administrator turned that on, and deletes the ones no title uses. Every API
// process runs the task manager, so an advisory lock keeps one pass writing to
// the shared folder.
type DownloadTrailersTask struct {
	downloader TrailerDownloader
	lock       clusterLock
}

func NewDownloadTrailersTask(pool *pgxpool.Pool, downloader TrailerDownloader) *DownloadTrailersTask {
	task := &DownloadTrailersTask{downloader: downloader}
	if pool != nil {
		task.lock = advisoryClusterLock{pool: pool, key: downloadTrailersAdvisoryLock, name: "trailer download"}
	}
	return task
}

func (t *DownloadTrailersTask) Key() string  { return "download_trailers" }
func (t *DownloadTrailersTask) Name() string { return "Download Trailers" }
func (t *DownloadTrailersTask) Description() string {
	return "Downloads one trailer for each movie and series in your libraries, and deletes trailers no title uses any more. Turn it on in the library settings."
}
func (t *DownloadTrailersTask) Category() taskmanager.TaskCategory {
	return taskmanager.TaskCategoryLibrary
}
func (t *DownloadTrailersTask) IsHidden() bool { return false }
func (t *DownloadTrailersTask) DefaultTriggers() []taskmanager.TriggerConfig {
	return []taskmanager.TriggerConfig{
		{Type: taskmanager.TriggerTypeInterval, IntervalMs: int64(6 * time.Hour / time.Millisecond)},
	}
}

// claim takes the cluster-wide lock, or succeeds at once without one.
func (t *DownloadTrailersTask) claim(ctx context.Context) (release func(), acquired bool, err error) {
	if t.lock == nil {
		return func() {}, true, nil
	}
	return t.lock.TryAcquire(ctx)
}

func (t *DownloadTrailersTask) Execute(ctx context.Context, progress taskmanager.ProgressReporter) error {
	release, acquired, err := t.claim(ctx)
	if err != nil {
		return fmt.Errorf("claiming trailer download: %w", err)
	}
	if !acquired {
		progress.Report(100, "Another server is downloading trailers")
		return nil
	}
	defer release()

	progress.Report(0, "Looking for titles without a trailer")
	result, err := t.downloader.Run(ctx, func(done, total int) {
		progress.Report(float64(done)*100/float64(max(total, 1)), fmt.Sprintf("Checked %d of %d trailers", done, total))
	})
	data, _ := json.Marshal(result)
	progress.SetResultData(data)
	if errors.Is(err, trailers.ErrNotInstalled) {
		progress.Report(100, "yt-dlp is not installed on this server")
		return nil
	}
	if errors.Is(err, trailers.ErrWrongFolder) {
		progress.Report(100, "Nothing was changed: the downloaded trailers are in another folder than the one this server sees. Check that the trailer folder is mounted and shared by every server")
		return nil
	}
	if err != nil {
		return fmt.Errorf("downloading trailers: %w", err)
	}
	progress.Report(100, downloadTrailersMessage(result))
	return nil
}

func downloadTrailersMessage(r trailers.Result) string {
	message := fmt.Sprintf("Downloaded %d trailers", r.Downloaded)
	if r.Disabled {
		message = "Trailer downloads are off"
	}
	if r.Failed > 0 {
		message += fmt.Sprintf("; %d failed", r.Failed)
	}
	if r.Removed > 0 {
		message += fmt.Sprintf("; removed %d", r.Removed)
	}
	if r.Full {
		message += "; stopped at the storage limit"
	}
	if r.Stopped {
		message += "; stopped early because YouTube kept refusing downloads"
	}
	return message
}
