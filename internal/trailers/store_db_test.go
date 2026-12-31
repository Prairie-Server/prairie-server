package trailers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func storeTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("PRAIRIE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PRAIRIE_TEST_DATABASE_URL is not set")
	}
	admin, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := pgx.Identifier{fmt.Sprintf("trailers_%d", time.Now().UnixNano())}.Sanitize()
	execSQL(t, admin, "CREATE SCHEMA "+schema)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	})
	for _, table := range []string{"media_folders", "media_items", "media_files", "item_videos", "media_item_libraries", "trailer_downloads"} {
		execSQL(t, admin, "CREATE TABLE "+schema+"."+table+" (LIKE public."+table+" INCLUDING ALL)")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ", public"
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func addVideo(t *testing.T, pool *pgxpool.Pool, contentID, kind, siteKey string, official bool) {
	t.Helper()
	execSQL(t, pool, `INSERT INTO item_videos (id, content_id, provider, provider_key, kind, site, site_key, name, is_official)
		SELECT count(*) + 1, $1::text, 'tmdb', $3::text, $2::text, 'youtube', $3::text, 'Trailer', $4::boolean FROM item_videos`,
		contentID, kind, siteKey, official)
}

func TestPGStore(t *testing.T) {
	pool := storeTestPool(t)
	store := NewPGStore(pool)
	ctx := t.Context()
	execSQL(t, pool, `INSERT INTO media_folders (id, type, name, enabled) VALUES (1, 'movies', 'On', true), (2, 'movies', 'Off', false)`)
	execSQL(t, pool, `INSERT INTO media_items (content_id, type, title) VALUES
		('new', 'movie', 'New'), ('old', 'series', 'Old'), ('hidden', 'movie', 'Hidden'), ('nofile', 'movie', 'No file'), ('book', 'audiobook', 'Book')`)
	for id, file := range []struct {
		folder  int
		content string
	}{{1, "new"}, {1, "old"}, {2, "hidden"}, {1, "book"}} {
		execSQL(t, pool, `INSERT INTO media_files (id, media_folder_id, file_path, content_id, created_at)
			VALUES ($1::int, $2, '/media/' || $1::text, $3, now() - make_interval(days => $1::int))`, id+1, file.folder, file.content)
	}
	addVideo(t, pool, "new", "trailer", key(1), false)
	addVideo(t, pool, "new", "trailer", key(2), true)
	addVideo(t, pool, "new", "clip", key(3), true)
	for i, content := range []string{"old", "hidden", "nofile", "book"} {
		addVideo(t, pool, content, "trailer", key(4+i), true)
	}

	candidates := func(want ...string) {
		t.Helper()
		got, err := store.Candidates(ctx, testNow, 10)
		if err != nil {
			t.Fatal(err)
		}
		keys := []string{}
		for _, c := range got {
			keys = append(keys, c.SiteKey)
		}
		if !slices.Equal(keys, want) {
			t.Fatalf("candidates = %v, want %v", keys, want)
		}
	}
	candidates(key(2), key(4))

	// While the official trailer waits, the title's other one gets its turn.
	if err := store.MarkFailed(ctx, key(2), "private", 1, testNow.Add(day)); err != nil {
		t.Fatal(err)
	}
	candidates(key(1), key(4))
	if err := store.MarkFailed(ctx, key(2), "private", 2, testNow.Add(-day)); err != nil {
		t.Fatal(err)
	}
	// A failed trailer that is due again waits behind one never tried.
	got, err := store.Candidates(ctx, testNow, 10)
	if err != nil || !slices.Equal(got, []Candidate{{SiteKey: key(4)}, {SiteKey: key(2), Attempts: 2}}) {
		t.Fatalf("candidates = %+v, err = %v", got, err)
	}

	want := Download{SiteKey: key(1), FileName: fileName(key(1)), FolderID: "folder", Size: 5, DownloadedAt: testNow}
	if err := store.MarkReady(ctx, want); err != nil {
		t.Fatal(err)
	}
	candidates(key(4))
	d, err := store.ForItem(ctx, "new", key(1))
	if err != nil || d.FileName != want.FileName || d.FolderID != want.FolderID || d.Size != 5 || !d.DownloadedAt.Equal(testNow) {
		t.Fatalf("download = %+v, err = %v", d, err)
	}
	for _, miss := range [][2]string{{"old", key(1)}, {"new", key(2)}} {
		if _, err := store.ForItem(ctx, miss[0], miss[1]); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%v: err = %v", miss, err)
		}
	}

	if unused, err := store.Unused(ctx); err != nil || len(unused) != 0 {
		t.Fatalf("unused = %v, err = %v", unused, err)
	}
	// The title is used through a library or a file, and unused without both.
	unusedKeys := func(want int) {
		t.Helper()
		if unused, err := store.Unused(ctx); err != nil || len(unused) != want {
			t.Fatalf("unused = %v, err = %v, want %d", unused, err, want)
		}
	}
	execSQL(t, pool, `INSERT INTO media_item_libraries (content_id, media_folder_id) VALUES ('new', 1)`)
	execSQL(t, pool, `DELETE FROM media_files WHERE content_id = 'new'`)
	unusedKeys(0)
	execSQL(t, pool, `DELETE FROM media_item_libraries`)
	unusedKeys(1)
	execSQL(t, pool, `INSERT INTO media_item_libraries (content_id, media_folder_id) VALUES ('new', 1)`)
	execSQL(t, pool, `DELETE FROM item_videos WHERE site_key = $1`, key(1))
	if unused, err := store.Unused(ctx); err != nil || len(unused) != 1 || unused[0].FolderID != want.FolderID {
		t.Fatalf("unused = %v, err = %v", unused, err)
	}
	if err := store.Delete(ctx, key(1)); err != nil {
		t.Fatal(err)
	}
	if ready, err := store.Ready(ctx); err != nil || len(ready) != 0 {
		t.Fatalf("ready = %v, err = %v", ready, err)
	}
}
