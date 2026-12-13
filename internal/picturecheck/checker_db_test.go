package picturecheck

import (
	"context"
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

// A pass records each file's verdict against the revision it read, skips the
// file until it changes, records nothing for a file it could not read, and
// leaves cover art and short clips alone.
func TestCheckerRecordsPictureIssuesDB(t *testing.T) {
	ctx := t.Context()
	pool := newPictureCheckTestPool(t)

	var folderID int
	if err := pool.QueryRow(ctx, `
		INSERT INTO media_folders (type, name, enabled)
		VALUES ('movies', 'Picture Check Test', true)
		RETURNING id`).Scan(&folderID); err != nil {
		t.Fatalf("seed folder: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.WithoutCancel(ctx), `DELETE FROM media_files WHERE media_folder_id = $1`, folderID)
		_, _ = pool.Exec(context.WithoutCancel(ctx), `DELETE FROM media_folders WHERE id = $1`, folderID)
	})

	insert := func(path string, duration int, codec string) int {
		t.Helper()
		var id int
		if err := pool.QueryRow(ctx, `
			INSERT INTO media_files (media_folder_id, file_path, file_size, file_modified_at, duration, video_tracks)
			VALUES ($1, $2, 1000, now(), $3, jsonb_build_array(jsonb_build_object('codec', $4::text, 'bit_depth', 8)))
			RETURNING id`, folderID, path, duration, codec).Scan(&id); err != nil {
			t.Fatalf("seed %s: %v", path, err)
		}
		return id
	}
	green := insert("/picturecheck/green.mkv", 5400, "av1")
	good := insert("/picturecheck/good.mkv", 5400, "hevc")
	unreadable := insert("/picturecheck/unreadable.mkv", 5400, "h264")
	coverArt := insert("/picturecheck/cover.mkv", 5400, "mjpeg")
	short := insert("/picturecheck/short.mkv", 30, "h264")

	greenFrame := mediasample.FrameStats{UMin: 0, UAvg: 1, UMax: 2, VMin: 0, VAvg: 1, VMax: 2, Chroma: true}
	goodFrame := mediasample.FrameStats{UMin: 80, UAvg: 127, UMax: 170, VMin: 90, VAvg: 129, VMax: 165, Chroma: true}
	sampled := map[string]int{}
	fixed := false
	checker := &Checker{pool: pool, batch: 2, sample: func(_ context.Context, req mediasample.Request) (mediasample.Result, error) {
		sampled[req.Input]++
		switch req.Input {
		case "/picturecheck/green.mkv":
			if fixed {
				return mediasample.Result{Frames: []mediasample.FrameStats{goodFrame, goodFrame, goodFrame}}, nil
			}
			return mediasample.Result{Frames: []mediasample.FrameStats{greenFrame, greenFrame, greenFrame}}, nil
		case "/picturecheck/good.mkv":
			return mediasample.Result{Frames: []mediasample.FrameStats{goodFrame, goodFrame, goodFrame}}, nil
		case "/picturecheck/unreadable.mkv":
			return mediasample.Result{}, &mediasample.Error{Reason: mediasample.ReasonExit}
		}
		t.Errorf("sampled %s, which is not a candidate", req.Input)
		return mediasample.Result{}, nil
	}}

	result, err := checker.Run(ctx, true, nil)
	if err != nil {
		t.Fatalf("first pass: %v", err)
	}
	if result.Broken != 1 || result.OK != 1 || result.Unreadable != 1 {
		t.Fatalf("first pass = %+v, want 1 broken, 1 ok, 1 unreadable", result)
	}
	if len(result.Files) != 1 || result.Files[0].ID != green || result.Files[0].Issue != IssueFlatChroma {
		t.Fatalf("broken files = %+v, want only file %d as flat_chroma", result.Files, green)
	}

	type recorded struct {
		checked bool
		issue   *string
		detail  *string
	}
	read := func(id int) recorded {
		t.Helper()
		var r recorded
		if err := pool.QueryRow(ctx, `
			SELECT picture_checked_at IS NOT NULL, picture_issue, picture_issue_detail
			FROM media_files WHERE id = $1`, id).Scan(&r.checked, &r.issue, &r.detail); err != nil {
			t.Fatalf("read file %d: %v", id, err)
		}
		return r
	}
	if r := read(green); !r.checked || r.issue == nil || *r.issue != string(IssueFlatChroma) || r.detail == nil {
		t.Fatalf("green file recorded %+v, want flat_chroma with a detail", r)
	}
	if r := read(good); !r.checked || r.issue != nil || r.detail != nil {
		t.Fatalf("good file recorded %+v, want checked with no issue", r)
	}
	for _, id := range []int{unreadable, coverArt, short} {
		if r := read(id); r.checked {
			t.Fatalf("file %d recorded %+v, want it left unchecked", id, r)
		}
	}

	// A second pass reads only the file it could not read before.
	result, err = checker.Run(ctx, true, nil)
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if result.Checked != 1 || result.Unreadable != 1 {
		t.Fatalf("second pass = %+v, want only the unreadable file again", result)
	}

	// A replaced file is checked again, and a fixed file loses its issue.
	if _, err := pool.Exec(ctx, `UPDATE media_files SET file_size = 2000 WHERE id = $1`, green); err != nil {
		t.Fatalf("replace green file: %v", err)
	}
	fixed = true
	if _, err := checker.Run(ctx, true, nil); err != nil {
		t.Fatalf("third pass: %v", err)
	}
	if r := read(green); !r.checked || r.issue != nil {
		t.Fatalf("replaced file recorded %+v, want its issue cleared", r)
	}
	if sampled["/picturecheck/green.mkv"] != 2 || sampled["/picturecheck/good.mkv"] != 1 {
		t.Fatalf("sampled %v, want the replaced file twice and the unchanged good file once", sampled)
	}
}
