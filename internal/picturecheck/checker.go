package picturecheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/fspath"
	"github.com/prairie-server/prairie-server/internal/mediasample"
	"github.com/prairie-server/prairie-server/internal/models"
	"github.com/prairie-server/prairie-server/internal/processmetrics"
	"github.com/prairie-server/prairie-server/internal/scanner"
)

const (
	checkBatchSize = 100
	// checkMaxTimeouts consecutive timed-out reads mean the storage is
	// stalled, not that a few files are slow. The pass stops and the next run
	// resumes.
	checkMaxTimeouts = 8
	// checkTimeoutSeconds bounds the read of one file's samples.
	checkTimeoutSeconds = 120
	// checkMinDurationSeconds skips clips too short to sample meaningfully.
	checkMinDurationSeconds = 60
	// recentWindow is how far back a scheduled pass looks for added or
	// reprobed files; a manual run checks the whole library.
	recentWindow = 72 * time.Hour
	// maxReportedFiles caps the broken files listed in one pass's result.
	maxReportedFiles = 50
	// maxDetailLength caps a recorded issue detail, which can quote ffmpeg.
	maxDetailLength = 400
)

// samplePoints are the shares of a file's duration sampled. The ends are
// avoided because credits and studio logos are often dark or monochrome.
var samplePoints = []float64{0.10, 0.50, 0.85}

// errStorageStalled ends a pass whose reads keep timing out.
var errStorageStalled = errors.New("media storage is not responding")

// BrokenFile is one file a pass found broken.
type BrokenFile struct {
	ID     int    `json:"id"`
	Path   string `json:"path"`
	Issue  Issue  `json:"issue"`
	Detail string `json:"detail"`
}

// Result counts what one pass did. OK and Broken are recorded on the file
// together with the size and mtime they were found for, so the file is not
// read again until it changes; a file whose own data ffmpeg cannot demux or
// decode is Broken (IssueUnreadable). Changed, Unreadable (a read that failed
// for a reason outside the file, such as ffmpeg itself or the storage) and
// TimedOut are read again on the next pass that covers them.
type Result struct {
	Checked    int          `json:"checked"`
	OK         int          `json:"ok"`
	Broken     int          `json:"broken"`
	Changed    int          `json:"changed"`
	Unreadable int          `json:"unreadable"`
	TimedOut   int          `json:"timed_out"`
	Files      []BrokenFile `json:"broken_files,omitempty"`
}

// Checker samples three frames of each candidate video file and records
// whether its picture is broken (see Classify) in media_files.picture_issue.
//
// Candidates are present files with a real first video track, longer than a
// minute, that were never checked or changed on disk since their check: a
// check records the size and mtime of the row it read, so a replaced file is
// checked again on its own. Readers of picture_issue must require
// picture_check_size = file_size, since a scan can update the row between
// passes.
type Checker struct {
	pool   *pgxpool.Pool
	batch  int
	sample func(ctx context.Context, req mediasample.Request) (mediasample.Result, error)
	// onDisk reports whether the file on disk is still the revision the
	// candidate row describes.
	onDisk func(ctx context.Context, file candidate) bool
	// probe reads a file's video encoder and the video packets near its end.
	probe func(ctx context.Context, path string, durationSeconds float64) (endProbe, error)
}

// NewChecker returns a checker over pool that samples with ffmpegPath, or nil
// without a pool.
func NewChecker(pool *pgxpool.Pool, ffmpegPath string) *Checker {
	if pool == nil {
		return nil
	}
	runner := mediasample.Runner{FFmpegPath: ffmpegPath, Workload: processmetrics.Analysis}
	ffprobePath := scanner.FFprobePathFromFFmpeg(ffmpegPath)
	probe := func(ctx context.Context, path string, durationSeconds float64) (endProbe, error) {
		return probeEnd(ctx, ffprobePath, path, durationSeconds)
	}
	return &Checker{pool: pool, batch: checkBatchSize, sample: runner.Run, probe: probe, onDisk: sameRevisionOnDisk}
}

type candidate struct {
	id         int
	path       string
	size       int64
	modifiedAt *time.Time
	duration   int64
	track      models.VideoTrack
}

// Run makes one pass. full checks every candidate in the library; otherwise
// only files added or reprobed in the last recentWindow are covered. progress,
// when non-nil, is called after each batch with the running totals and the
// share of media_files IDs covered, from 0 to 100.
func (c *Checker) Run(ctx context.Context, full bool, progress func(Result, float64)) (Result, error) {
	var result Result
	if c == nil || c.pool == nil {
		return result, nil
	}
	var maxID int
	if err := c.pool.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM media_files`).Scan(&maxID); err != nil {
		return result, fmt.Errorf("reading media_files id range: %w", err)
	}
	afterID := 0
	// Timeouts in a row; any other outcome resets the streak.
	timeouts := 0
	for {
		candidates, lastID, rowCount, err := c.loadCandidates(ctx, afterID, full)
		if err != nil {
			return result, err
		}
		if rowCount == 0 {
			return result, nil
		}
		afterID = lastID
		for _, file := range candidates {
			outcome, err := c.checkFile(ctx, file)
			if err != nil {
				return result, err
			}
			result.Checked++
			if outcome.kind != outcomeTimedOut {
				timeouts = 0
			}
			switch outcome.kind {
			case outcomeOK:
				result.OK++
			case outcomeBroken:
				result.Broken++
				if len(result.Files) < maxReportedFiles {
					result.Files = append(result.Files, BrokenFile{ID: file.id, Path: file.path, Issue: outcome.issue, Detail: outcome.detail})
				}
			case outcomeChanged:
				result.Changed++
			case outcomeUnreadable:
				result.Unreadable++
			case outcomeTimedOut:
				result.TimedOut++
				timeouts++
			}
			if timeouts >= checkMaxTimeouts {
				return result, fmt.Errorf("%w: %d picture reads in a row timed out after %ds",
					errStorageStalled, timeouts, checkTimeoutSeconds)
			}
		}
		if progress != nil && maxID > 0 {
			progress(result, min(100, float64(afterID)*100/float64(maxID)))
		}
		if rowCount < c.batch {
			return result, nil
		}
	}
}

type outcomeKind int

const (
	outcomeOK outcomeKind = iota
	outcomeBroken
	outcomeChanged
	outcomeUnreadable
	outcomeTimedOut
)

type outcome struct {
	kind   outcomeKind
	issue  Issue
	detail string
}

// loadCandidates returns the next batch after afterID, the last row ID read,
// and how many rows were read, which can exceed len(candidates) when a row's
// first video track does not decode.
func (c *Checker) loadCandidates(ctx context.Context, afterID int, full bool) (candidates []candidate, lastID, rowCount int, err error) {
	rows, err := c.pool.Query(ctx, `
		SELECT id, file_path, file_size, file_modified_at, duration, video_tracks->0
		FROM media_files
		WHERE id > $1
		  AND missing_since IS NULL
		  AND file_size IS NOT NULL
		  AND duration > $3
		  AND jsonb_typeof(video_tracks) = 'array'
		  AND jsonb_typeof(video_tracks->0) = 'object'
		  AND lower(COALESCE(video_tracks->0->>'codec', '')) NOT IN ('', 'mjpeg', 'jpeg', 'png', 'webp', 'gif', 'bmp')
		  AND (picture_checked_at IS NULL
		       OR picture_check_size IS DISTINCT FROM file_size
		       OR picture_check_modified_at IS DISTINCT FROM file_modified_at)
		  AND ($4::boolean
		       OR created_at > now() - $5 * interval '1 second'
		       OR probe_updated_at > now() - $5 * interval '1 second')
		ORDER BY id
		LIMIT $2`, afterID, c.batch, checkMinDurationSeconds, full, int64(recentWindow/time.Second))
	if err != nil {
		return nil, afterID, 0, fmt.Errorf("loading picture check candidates: %w", err)
	}
	defer rows.Close()
	lastID = afterID
	for rows.Next() {
		var file candidate
		var trackJSON []byte
		if err := rows.Scan(&file.id, &file.path, &file.size, &file.modifiedAt, &file.duration, &trackJSON); err != nil {
			return nil, afterID, 0, fmt.Errorf("scanning picture check candidate: %w", err)
		}
		lastID = file.id
		rowCount++
		if err := json.Unmarshal(trackJSON, &file.track); err != nil {
			slog.WarnContext(ctx, "picturecheck: skipping file with an unreadable video track",
				"component", "picturecheck", "file_id", file.id, "error", err)
			continue
		}
		if models.IsImageVideoCodec(file.track.Codec) {
			continue
		}
		candidates = append(candidates, file)
	}
	if err := rows.Err(); err != nil {
		return nil, afterID, 0, fmt.Errorf("iterating picture check candidates: %w", err)
	}
	return candidates, lastID, rowCount, nil
}

// checkFile returns an error only for a database failure or a canceled pass.
// A file that cannot be read is recorded as IssueUnreadable only when the
// cause lies in the file's own data (mediasample.Reason.Permanent); any other
// failed read is an outcome and is not recorded, so a broken ffmpeg or
// unreachable storage does not mark the library.
func (c *Checker) checkFile(ctx context.Context, file candidate) (outcome, error) {
	if err := ctx.Err(); err != nil {
		return outcome{}, err
	}
	seconds := make([]float64, 0, len(samplePoints))
	for _, share := range samplePoints {
		seconds = append(seconds, float64(file.duration)*share)
	}
	sampled, err := c.sample(ctx, mediasample.Request{
		Input:         file.path,
		Samples:       &mediasample.Samples{Seconds: seconds},
		Stats:         &mediasample.StatsOutput{CropWidth: 1, CropHeight: 1, Width: 160, BlackThresholds: []int{blackLuma}},
		Attempts:      []mediasample.Attempt{{TimeoutSeconds: checkTimeoutSeconds}},
		Threads:       1,
		VideoBitDepth: mediasample.VideoBitDepthHint(models.NormalizeVideoBitDepth(file.track.BitDepth, file.track.PixelFormat, file.track.Profile)),
		Background:    true,
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return outcome{}, ctxErr
	}
	// The row guard below only proves the row did not change. A file replaced
	// on disk before a scan notices would otherwise have its verdict recorded
	// against the old revision and then skipped.
	if !c.onDisk(ctx, file) {
		return outcome{kind: outcomeChanged}, nil
	}
	if err != nil {
		var sampleErr *mediasample.Error
		if errors.As(err, &sampleErr) && sampleErr.Reason == mediasample.ReasonTimeout {
			slog.WarnContext(ctx, "picturecheck: picture read timed out",
				"component", "picturecheck", "file_id", file.id, "path", file.path)
			return outcome{kind: outcomeTimedOut}, nil
		}
		if reason := mediasample.Classify(err); reason.Permanent() {
			return c.record(ctx, file, IssueUnreadable, fmt.Sprintf("%s: %v", reason, err))
		}
		slog.DebugContext(ctx, "picturecheck: could not read the picture",
			"component", "picturecheck", "file_id", file.id, "path", file.path, "error", err)
		return outcome{kind: outcomeUnreadable}, nil
	}
	if len(sampled.Frames) == 0 {
		return outcome{kind: outcomeUnreadable}, nil
	}
	issue, detail := Classify(sampled.Frames)
	// The end probe finds a file cut short, which seeks past its end land on
	// its last keyframe without an error, and names the encoder of a broken
	// file. A failed probe leaves the sampled verdict as it is.
	probe, probeErr := c.probe(ctx, file.path, float64(file.duration))
	if ctxErr := ctx.Err(); ctxErr != nil {
		return outcome{}, ctxErr
	}
	if probeErr != nil {
		slog.DebugContext(ctx, "picturecheck: could not probe the end of the file",
			"component", "picturecheck", "file_id", file.id, "path", file.path, "error", probeErr)
	} else {
		if issue == "" && probe.truncated(float64(file.duration)) {
			issue, detail = IssueTruncated, fmt.Sprintf("video ends near %s of %s",
				formatClock(probe.LastSeconds), formatClock(float64(file.duration)))
		}
		if hint := encoderHint(probe.Encoder); issue != "" && hint != "" {
			detail += "; " + hint
		}
	}
	return c.record(ctx, file, issue, detail)
}

// record writes a verdict against the revision of the file that was read.
func (c *Checker) record(ctx context.Context, file candidate, issue Issue, detail string) (outcome, error) {
	detail = truncateDetail(detail)
	result := outcome{kind: outcomeOK}
	if issue != "" {
		result = outcome{kind: outcomeBroken, issue: issue, detail: detail}
	}
	// Record against the exact revision that was read. The size and mtime
	// are copied from the row, so a later scan that sees a new file makes it
	// a candidate again.
	tag, err := c.pool.Exec(ctx, `
		UPDATE media_files
		SET picture_checked_at = now(),
		    picture_check_size = file_size,
		    picture_check_modified_at = file_modified_at,
		    picture_issue = NULLIF($4, ''),
		    picture_issue_detail = NULLIF($5, '')
		WHERE id = $1
		  AND file_size = $2
		  AND file_modified_at IS NOT DISTINCT FROM $3::timestamptz`,
		file.id, file.size, file.modifiedAt, string(issue), detail)
	if err != nil {
		return outcome{}, fmt.Errorf("recording picture check for file %d: %w", file.id, err)
	}
	if tag.RowsAffected() == 0 {
		return outcome{kind: outcomeChanged}, nil
	}
	if issue != "" {
		slog.WarnContext(ctx, "picturecheck: video file has a broken picture",
			"component", "picturecheck", "file_id", file.id, "path", file.path, "issue", issue, "detail", detail)
	}
	return result, nil
}

// sameRevisionOnDisk stats the file after it was read and compares its size
// and modification time with the candidate row, as a scan would.
func sameRevisionOnDisk(ctx context.Context, file candidate) bool {
	info, err := fspath.StatContext(ctx, file.path)
	if err != nil || info.Size() != file.size || file.modifiedAt == nil {
		return false
	}
	return models.NormalizeFileModifiedAt(*file.modifiedAt).Equal(models.NormalizeFileModifiedAt(info.ModTime()))
}

// formatClock formats seconds as h:mm:ss.
func formatClock(seconds float64) string {
	total := max(0, int64(seconds))
	return fmt.Sprintf("%d:%02d:%02d", total/3600, total/60%60, total%60)
}

// truncateDetail bounds a detail to maxDetailLength bytes on a rune boundary
// and keeps it to one line.
func truncateDetail(detail string) string {
	detail = strings.Join(strings.Fields(detail), " ")
	if len(detail) <= maxDetailLength {
		return detail
	}
	cut := maxDetailLength
	for cut > 0 && !utf8.RuneStart(detail[cut]) {
		cut--
	}
	return detail[:cut] + "…"
}
