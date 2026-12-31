package autofetch

import (
	"context"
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
	schema := pgx.Identifier{fmt.Sprintf("subtitle_autofetch_%d", time.Now().UnixNano())}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	})
	for _, table := range []string{"media_folders", "media_items", "media_files", "downloaded_subtitles", "subtitle_auto_downloads", "subtitle_ai_jobs"} {
		if _, err := admin.Exec(t.Context(), "CREATE TABLE "+schema+"."+table+" (LIKE public."+table+" INCLUDING ALL)"); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	// public still provides canonical_language_code.
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ", public"
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func seedLibrary(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec(t, pool, `INSERT INTO media_folders (id, type, name, enabled) VALUES (1, 'movies', 'On', true), (2, 'movies', 'Off', false)`)
	exec(t, pool, `INSERT INTO media_items (content_id, type, title) VALUES ('movie', 'movie', 'Movie'), ('show', 'series', 'Show'), ('book', 'audiobook', 'Book')`)
}

func addFile(t *testing.T, pool *pgxpool.Pool, id int, contentID, extra string) {
	t.Helper()
	exec(t, pool, `INSERT INTO media_files (id, media_folder_id, file_path, content_id, created_at)
		VALUES ($1, 1, $2, $3, now() - make_interval(days => $4))`, id, fmt.Sprintf("/media/%d.mkv", id), contentID, id)
	if extra != "" {
		exec(t, pool, `UPDATE media_files SET `+extra+` WHERE id = $1`, id)
	}
}

func TestStoreFindsFilesMissingALanguageDB(t *testing.T) {
	pool := storeTestPool(t)
	seedLibrary(t, pool)
	files := []struct {
		contentID, extra string
		want             []string
	}{
		{"movie", "", []string{"en", "pt-BR"}},
		{"movie", `subtitle_tracks = '[{"language":"eng"}]'`, []string{"pt-BR"}},
		{"movie", `subtitle_tracks = '[{"language":"eng","forced":true}]'`, []string{"en", "pt-BR"}},
		{"movie", `external_subtitles = '[{"language":"pt-PT"}]'`, []string{"en"}},
		{"movie", `external_subtitles = 'null'`, []string{"en", "pt-BR"}},
		{"show", "", nil},
		{"show", `episode_id = 'episode'`, []string{"en", "pt-BR"}},
		{"book", "", nil},
		{"movie", `missing_since = now()`, nil},
		{"movie", `media_folder_id = 2`, nil},
		{"movie", `presentation_part_total = 2`, nil},
	}
	for i, file := range files {
		addFile(t, pool, i+1, file.contentID, file.extra)
	}
	addFile(t, pool, 100, "movie", "")
	exec(t, pool, `INSERT INTO downloaded_subtitles (id, media_file_id, provider, language, format, s3_key) VALUES (1, 100, 'subdl', 'en', 'srt', 'k')`)

	store := NewPGStore(pool)
	languages := []string{"en", "pt-BR"}
	check := func(fileID int, want []string) {
		t.Helper()
		wanted, err := store.MissingFrom(t.Context(), fileID, languages)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, w := range wanted {
			got = append(got, w.Language)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("file %d is missing %v, want %v", fileID, got, want)
		}
	}
	for i, file := range files {
		check(i+1, file.want)
	}
	check(100, []string{"pt-BR"})
}

func TestStoreListsFilesToTranscribeDB(t *testing.T) {
	pool := storeTestPool(t)
	seedLibrary(t, pool)
	const english = `audio_tracks = '[{"language":"jpn"},{"language":"en-US"}]'`
	for id, file := range map[int]struct{ extra, outcome string }{
		1: {english, "not_found"},
		2: {english, "not_found"},
		3: {english, "failed"},
		4: {`audio_tracks = '[{"language":"jpn"}]'`, "not_found"},
		5: {`audio_tracks = 'null'`, "not_found"},
		6: {english + `, subtitle_tracks = '[{"language":"eng"}]'`, "not_found"},
		7: {english, "not_found"},
		8: {english, "not_found"},
		9: {english, "not_found"},
	} {
		addFile(t, pool, id, "movie", file.extra)
		exec(t, pool, `INSERT INTO subtitle_auto_downloads (media_file_id, language, outcome) VALUES ($1, 'en', $2)`, id, file.outcome)
	}
	job := func(id int, status, age string) {
		t.Helper()
		exec(t, pool, `INSERT INTO subtitle_ai_jobs (id, media_file_id, kind, target_language, status, idempotency_key, created_at)
			VALUES ($1, $1, 'transcribe', '', $2, $3, now() - $4::text::interval)`, id, status, fmt.Sprint(id), age)
	}
	job(7, "failed", "1 day")
	job(8, "failed", "8 days")
	job(9, "completed", "8 days")

	store := NewPGStore(pool)
	check := func(fileID, limit int, want ...Wanted) {
		t.Helper()
		got, err := store.Untranscribed(t.Context(), []string{"en"}, fileID, limit)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("untranscribed = %v, %v; want %v", got, err, want)
		}
	}
	check(0, 10, Wanted{1, "en"}, Wanted{2, "en"}, Wanted{8, "en"})
	check(0, 1, Wanted{1, "en"})
	check(2, 10, Wanted{2, "en"})
	check(4, 10)
}

func TestStoreSchedulesSearchesDB(t *testing.T) {
	pool := storeTestPool(t)
	seedLibrary(t, pool)
	ctx := t.Context()
	store := NewPGStore(pool)
	first, second := Wanted{1, "en"}, Wanted{2, "en"}
	addFile(t, pool, 1, "movie", "")
	addFile(t, pool, 2, "movie", "")

	due := func(want ...Wanted) {
		t.Helper()
		got, err := store.Due(ctx, []string{"en"}, 10)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("due = %v, %v; want %v", got, err, want)
		}
	}
	claim := func(playing, want bool) {
		t.Helper()
		got, err := store.Claim(ctx, first, playing, time.Hour)
		if err != nil || got != want {
			t.Fatalf("claim(playing %v) = %v, %v; want %v", playing, got, err, want)
		}
	}
	finish := func(outcome Outcome) {
		t.Helper()
		if err := store.Finish(ctx, first, outcome); err != nil {
			t.Fatal(err)
		}
	}
	// age moves the last search into the past.
	age := func(by string) {
		t.Helper()
		exec(t, pool, `UPDATE subtitle_auto_downloads SET last_attempt_at = last_attempt_at - $1::text::interval,
			next_attempt_at = next_attempt_at - $1::text::interval`, by)
	}

	due(first, second) // newest file first
	claim(false, true)
	claim(true, false) // someone else holds it
	due(second)
	if err := store.Release(ctx, first); err != nil {
		t.Fatal(err)
	}
	claim(false, true)

	// A miss: a week for the schedule, a day for playback.
	finish(OutcomeNotFound)
	due(second)
	claim(false, false)
	claim(true, false)
	age("25 hours")
	claim(false, false)
	claim(true, true)

	// The second miss waits two weeks.
	finish(OutcomeNotFound)
	age("13 days")
	due(second)
	age("2 days")
	due(second, first) // never searched comes before overdue

	// A failure: a day for the schedule, ten minutes for playback.
	claim(false, true)
	finish(OutcomeFailed)
	claim(true, false)
	age("11 minutes")
	claim(false, false)
	claim(true, true)

	// Once downloaded, it is never searched again.
	finish(OutcomeDownloaded)
	age("365 days")
	claim(false, false)
	claim(true, false)
	due(second)
}
