package watchsync

import (
	"testing"
)

// One call marks many exports, keeps each export's own message, and leaves
// settled and unlisted exports alone.
func TestMarkHistoryExportStatusesDB(t *testing.T) {
	ctx := t.Context()
	repo, conn, now := newSyncStateTestConnection(t)
	var exports []HistoryExport
	for _, historyID := range []string{"one", "two", "settled", "unlisted"} {
		status := historyExportStatusPending
		if historyID == "settled" {
			status = historyExportStatusSent
		}
		exports = append(exports, HistoryExport{ConnectionID: conn.ID, HistoryID: historyID, MediaItemID: testMovieMediaID,
			WatchedAt: now, ProviderItemKey: "tmdb:1", Status: status})
	}
	if err := repo.UpsertHistoryExports(ctx, exports); err != nil {
		t.Fatal(err)
	}
	type row struct {
		id, status, lastError string
		attempts              int
	}
	read := func() map[string]row {
		t.Helper()
		rows, err := repo.pool.Query(ctx, `SELECT history_id, id::text, status, last_error, attempt_count
			FROM watch_provider_history_exports WHERE connection_id = $1`, conn.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string]row{}
		for rows.Next() {
			var historyID string
			var r row
			if err := rows.Scan(&historyID, &r.id, &r.status, &r.lastError, &r.attempts); err != nil {
				t.Fatal(err)
			}
			got[historyID] = r
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return got
	}
	before := read()
	if err := repo.MarkHistoryExportStatuses(ctx, historyExportStatusFailed, nil); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkHistoryExportStatuses(ctx, historyExportStatusFailed, map[string]string{
		before["one"].id: "first", before["two"].id: "second", before["settled"].id: "third",
	}); err != nil {
		t.Fatal(err)
	}
	after := read()
	want := map[string]row{
		"one":      {before["one"].id, historyExportStatusFailed, "first", 1},
		"two":      {before["two"].id, historyExportStatusFailed, "second", 1},
		"settled":  before["settled"],
		"unlisted": before["unlisted"],
	}
	for historyID, w := range want {
		if after[historyID] != w {
			t.Errorf("export %s = %+v, want %+v", historyID, after[historyID], w)
		}
	}
}

// One call records each item's own error, and a mark for several items covers
// exactly those.
func TestMarkListItemsDB(t *testing.T) {
	ctx := t.Context()
	repo, conn, now := newSyncStateTestConnection(t)
	var states []ListItemState
	for _, id := range []string{"movie:one", "movie:two", "movie:three"} {
		states = append(states, ListItemState{ConnectionID: conn.ID, ListKind: ListKindFavorites, MediaItemID: id,
			ProviderItemKey: "key:" + id, Kind: "movie", LocalPresent: true, LastSeenLocalAt: &now})
	}
	if err := repo.UpsertListItemStates(ctx, states); err != nil {
		t.Fatal(err)
	}
	type row struct {
		lastError string
		remote    bool
	}
	check := func(want map[string]row) {
		t.Helper()
		for id, w := range want {
			var got row
			if err := repo.pool.QueryRow(ctx, `SELECT last_error, remote_present FROM watch_provider_list_items
				WHERE connection_id = $1 AND media_item_id = $2`, conn.ID, id).Scan(&got.lastError, &got.remote); err != nil {
				t.Fatal(err)
			}
			if got != w {
				t.Errorf("item %s = %+v, want %+v", id, got, w)
			}
		}
	}
	if err := repo.MarkListItemErrors(ctx, conn.ID, ListKindFavorites, map[string]string{"movie:one": "first", "movie:two": "second"}); err != nil {
		t.Fatal(err)
	}
	check(map[string]row{"movie:one": {"first", false}, "movie:two": {"second", false}, "movie:three": {"", false}})
	if err := repo.MarkListItemsExported(ctx, conn.ID, ListKindFavorites, []string{"movie:two", "movie:three"}, now); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkListItemsExported(ctx, conn.ID, ListKindFavorites, nil, now); err != nil {
		t.Fatal(err)
	}
	check(map[string]row{"movie:one": {"first", false}, "movie:two": {"", true}, "movie:three": {"", true}})
}
