package picturecheck

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/envutil"
	"github.com/prairie-server/prairie-server/internal/mediasample"
)

func newPictureCheckTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := envutil.Getenv("PRAIRIE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PRAIRIE_TEST_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// pictureCheckFixture is a test folder of candidate files and a checker
// whose sampler returns a fixed picture per path.
type pictureCheckFixture struct {
	t        *testing.T
	pool     *pgxpool.Pool
	folderID int
	sampled  map[string]int
	fixed    bool
	replaced map[string]bool
	checker  *Checker
}

var (
	greenFrame = mediasample.FrameStats{UMin: 0, UAvg: 1, UMax: 2, VMin: 0, VAvg: 1, VMax: 2, Chroma: true}
	goodFrame  = mediasample.FrameStats{UMin: 80, UAvg: 127, UMax: 170, VMin: 90, VAvg: 129, VMax: 165, Chroma: true}
)

func newPictureCheckFixture(t *testing.T) *pictureCheckFixture {
	t.Helper()
	ctx := t.Context()
	f := &pictureCheckFixture{t: t, pool: newPictureCheckTestPool(t), sampled: map[string]int{}, replaced: map[string]bool{}}
	if err := f.pool.QueryRow(ctx, `
		INSERT INTO media_folders (type, name, enabled)
		VALUES ('movies', 'Picture Check Test', true)
		RETURNING id`).Scan(&f.folderID); err != nil {
		t.Fatalf("seed folder: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM media_files WHERE media_folder_id = $1`, f.folderID)
		_, _ = f.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM media_folders WHERE id = $1`, f.folderID)
	})
	f.checker = &Checker{pool: f.pool, batch: 2, sample: f.sample, probe: probeFixture, onDisk: func(_ context.Context, file candidate) bool {
		return !f.replaced[file.path]
	}}
	return f
}

func (f *pictureCheckFixture) sample(_ context.Context, req mediasample.Request) (mediasample.Result, error) {
	f.sampled[req.Input]++
	frames := func(frame mediasample.FrameStats) mediasample.Result {
		return mediasample.Result{Frames: []mediasample.FrameStats{frame, frame, frame}}
	}
	switch req.Input {
	case "/picturecheck/green.mkv":
		if f.fixed {
			return frames(goodFrame), nil
		}
		return frames(greenFrame), nil
	case "/picturecheck/good.mkv", "/picturecheck/swapped.mkv", "/picturecheck/cut.mkv":
		return frames(goodFrame), nil
	case "/picturecheck/unreadable.mkv":
		return mediasample.Result{}, &mediasample.Error{Reason: mediasample.ReasonExit}
	case "/picturecheck/corrupt.mkv":
		return mediasample.Result{}, &mediasample.Error{Reason: mediasample.ReasonExit, Attempts: []mediasample.AttemptError{{
			Reason: mediasample.ReasonExit, StderrTail: "corrupt.mkv: Invalid data found when processing input",
		}}}
	}
	f.t.Errorf("sampled %s, which is not a candidate", req.Input)
	return mediasample.Result{}, nil
}

// probeFixture finds cut.mkv ending at 0:33:20 and names green.mkv's
// hardware encoder; other files cannot be probed.
func probeFixture(_ context.Context, path string, _ float64) (endProbe, error) {
	switch path {
	case "/picturecheck/cut.mkv":
		return endProbe{LastSeconds: 2000, Encoder: "libx265"}, nil
	case "/picturecheck/green.mkv":
		return endProbe{LastSeconds: 5300, Encoder: "Lavc61.19.101 av1_nvenc"}, nil
	}
	return endProbe{}, errors.New("no probe for this file")
}

func (f *pictureCheckFixture) insert(path string, duration int, codec string) int {
	f.t.Helper()
	var id int
	if err := f.pool.QueryRow(f.t.Context(), `
		INSERT INTO media_files (media_folder_id, file_path, file_size, file_modified_at, duration, video_tracks)
		VALUES ($1, $2, 1000, now(), $3, jsonb_build_array(jsonb_build_object('codec', $4::text, 'bit_depth', 8)))
		RETURNING id`, f.folderID, path, duration, codec).Scan(&id); err != nil {
		f.t.Fatalf("seed %s: %v", path, err)
	}
	return id
}

type recordedPicture struct {
	checked bool
	issue   *string
	detail  *string
}

func (f *pictureCheckFixture) read(id int) recordedPicture {
	f.t.Helper()
	var r recordedPicture
	if err := f.pool.QueryRow(f.t.Context(), `
		SELECT picture_checked_at IS NOT NULL, picture_issue, picture_issue_detail
		FROM media_files WHERE id = $1`, id).Scan(&r.checked, &r.issue, &r.detail); err != nil {
		f.t.Fatalf("read file %d: %v", id, err)
	}
	return r
}

// expectIssue fails unless file id was recorded with issue and a detail
// containing want.
func (f *pictureCheckFixture) expectIssue(id int, issue Issue, want string) {
	f.t.Helper()
	r := f.read(id)
	if !r.checked || r.issue == nil || *r.issue != string(issue) || r.detail == nil || !strings.Contains(*r.detail, want) {
		f.t.Fatalf("file %d recorded %+v, want %s with %q in its detail", id, r, issue, want)
	}
}

func (f *pictureCheckFixture) run(name string) Result {
	f.t.Helper()
	result, err := f.checker.Run(f.t.Context(), true, nil)
	if err != nil {
		f.t.Fatalf("%s: %v", name, err)
	}
	return result
}

// A pass records each file's verdict against the revision it read, skips the
// file until it changes, records nothing for a file it could not read or that
// changed on disk, and leaves cover art and short clips alone.
func TestCheckerRecordsPictureIssuesDB(t *testing.T) {
	f := newPictureCheckFixture(t)
	green := f.insert("/picturecheck/green.mkv", 5400, "av1")
	good := f.insert("/picturecheck/good.mkv", 5400, "hevc")
	unreadable := f.insert("/picturecheck/unreadable.mkv", 5400, "h264")
	swapped := f.insert("/picturecheck/swapped.mkv", 5400, "h264")
	coverArt := f.insert("/picturecheck/cover.mkv", 5400, "mjpeg")
	short := f.insert("/picturecheck/short.mkv", 30, "h264")
	corrupt := f.insert("/picturecheck/corrupt.mkv", 5400, "h264")
	cut := f.insert("/picturecheck/cut.mkv", 5400, "hevc")
	f.replaced["/picturecheck/swapped.mkv"] = true

	result := f.run("first pass")
	if result.Broken != 3 || result.OK != 1 || result.Unreadable != 1 || result.Changed != 1 {
		t.Fatalf("first pass = %+v, want 3 broken, 1 ok, 1 unreadable, 1 changed", result)
	}
	issues := map[int]Issue{}
	for _, file := range result.Files {
		issues[file.ID] = file.Issue
	}
	if len(issues) != 3 || issues[green] != IssueFlatChroma || issues[corrupt] != IssueUnreadable || issues[cut] != IssueTruncated {
		t.Fatalf("broken files = %+v, want %d flat_chroma, %d unreadable, %d truncated", result.Files, green, corrupt, cut)
	}
	f.expectIssue(green, IssueFlatChroma, "av1_nvenc (hardware)")
	f.expectIssue(corrupt, IssueUnreadable, "invalid_data")
	f.expectIssue(cut, IssueTruncated, "0:33:20 of 1:30:00")
	if r := f.read(good); !r.checked || r.issue != nil || r.detail != nil {
		t.Fatalf("good file recorded %+v, want checked with no issue", r)
	}
	for _, id := range []int{unreadable, swapped, coverArt, short} {
		if r := f.read(id); r.checked {
			t.Fatalf("file %d recorded %+v, want it left unchecked", id, r)
		}
	}

	// A second pass reads only the files it could not record before.
	if result := f.run("second pass"); result.Checked != 2 || result.Unreadable != 1 || result.Changed != 1 {
		t.Fatalf("second pass = %+v, want only the unreadable and swapped files again", result)
	}

	// A replaced file is checked again, and a fixed file loses its issue.
	if _, err := f.pool.Exec(t.Context(), `UPDATE media_files SET file_size = 2000 WHERE id = $1`, green); err != nil {
		t.Fatalf("replace green file: %v", err)
	}
	f.fixed = true
	f.run("third pass")
	if r := f.read(green); !r.checked || r.issue != nil {
		t.Fatalf("replaced file recorded %+v, want its issue cleared", r)
	}
	if f.sampled["/picturecheck/green.mkv"] != 2 || f.sampled["/picturecheck/good.mkv"] != 1 {
		t.Fatalf("sampled %v, want the replaced file twice and the unchanged good file once", f.sampled)
	}
}
