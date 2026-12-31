package livetvlegacy

import (
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// One statement extends every listed row, never shortens an expiry, and takes
// the latest time when a programme is listed twice.
func TestTouchExpiriesDB(t *testing.T) {
	dsn := os.Getenv("PRAIRIE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PRAIRIE_TEST_DATABASE_URL is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	index := newPgArtworkIndex(pool)
	suffix := uuid.NewString()
	extended, kept, pending := "extended-"+suffix, "kept-"+suffix, "pending-"+suffix
	ids := []string{extended, kept, pending}
	defer func() {
		_, _ = pool.Exec(ctx, "DELETE FROM livetv_artwork_cache WHERE subject_id = ANY($1)", ids)
	}()
	base := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	for _, id := range []string{extended, kept} {
		if err := index.MarkReady(ctx, ArtworkKindProgram, id, "src", "path", base); err != nil {
			t.Fatal(err)
		}
	}
	if err := index.UpsertPending(ctx, ArtworkKindProgram, pending, "src", base); err != nil {
		t.Fatal(err)
	}
	if err := index.TouchExpiries(ctx, ArtworkKindProgram, nil); err != nil {
		t.Fatal(err)
	}
	if err := index.TouchExpiries(ctx, ArtworkKindProgram, []artworkTouch{
		{extended, base.Add(2 * time.Hour)},
		{extended, base.Add(time.Hour)},
		{kept, base.Add(-time.Minute)},
		{pending, base.Add(time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := index.LookupMany(ctx, ArtworkKindProgram, ids)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]time.Time{extended: base.Add(2 * time.Hour), kept: base, pending: base} {
		row := rows[id]
		if row == nil || row.ExpiresAt == nil || !row.ExpiresAt.Equal(want) {
			t.Errorf("row %s = %+v, want expiry %s", id, row, want)
		}
	}
}
