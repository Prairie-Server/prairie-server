package catalog

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestItemAliasBackfillDoesNotDuplicateRebrandedRowsDB(t *testing.T) {
	pool := newTestPool(t)
	ctx := t.Context()
	contentID := fmt.Sprintf("alias-backfill-%d", time.Now().UnixNano())
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed (%s): %v", sql, err)
		}
	}
	const taskKey = "media_item_aliases_v1"
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM media_items WHERE content_id = $1`,
			`DELETE FROM media_item_aliases WHERE content_id = $1`,
		} {
			if _, err := pool.Exec(context.Background(), sql, contentID); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
		if _, err := pool.Exec(context.Background(),
			`DELETE FROM media_item_alias_backfill_state WHERE task_key = $1`, taskKey); err != nil {
			t.Errorf("clean up backfill state: %v", err)
		}
	})

	exec(`INSERT INTO media_items (content_id, type, title, sort_title, original_title, original_language)
		VALUES ($1, 'movie', 'Alias Backfill', 'alias backfill', 'Titre Original', 'fr')`, contentID)
	exec(`INSERT INTO media_item_localizations (content_id, language, title)
		VALUES ($1, 'de', 'Deutscher Titel')`, contentID)
	// The rows an earlier run left behind, as the rebrand migration renamed them.
	exec(`INSERT INTO media_item_aliases (content_id, title, language, kind, provider, snapshot_language)
		VALUES ($1, 'Titre Original', 'fr', 'original', 'prairie.backfill', ''),
		       ($1, 'Deutscher Titel', 'de', 'localized', 'prairie.backfill', '')`, contentID)
	exec(`DELETE FROM media_item_alias_backfill_state WHERE task_key = $1`, taskKey)

	// Start just before this item so the batch holds only it.
	after := contentID[:len(contentID)-1]
	if _, _, err := NewItemAliasRepository(pool).BackfillBatch(ctx, after, 1); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	var total, rebranded int
	if err := pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE provider = 'prairie.backfill')
		FROM media_item_aliases WHERE content_id = $1`, contentID).Scan(&total, &rebranded); err != nil {
		t.Fatalf("count aliases: %v", err)
	}
	if total != 2 || rebranded != 2 {
		t.Errorf("aliases = %d with %d from prairie.backfill, want 2 and 2", total, rebranded)
	}
}
