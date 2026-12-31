package handlers

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/catalog"
	"github.com/prairie-server/prairie-server/internal/scanner"
	"github.com/prairie-server/prairie-server/internal/userstore/pgstore"
)

// TestItemCardsBatchProgressDB checks which resume points the batch cards
// carry: only the requesting profile's own, and only for titles it has started
// and not finished.
func TestItemCardsBatchProgressDB(t *testing.T) {
	dsn := os.Getenv("PRAIRIE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PRAIRIE_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	insertID := func(sql string, args ...any) int {
		t.Helper()
		var id int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	prefix := fmt.Sprintf("batch-progress-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanup := context.Background()
		_, _ = pool.Exec(cleanup, `DELETE FROM users WHERE username LIKE $1`, prefix+"%")
		_, _ = pool.Exec(cleanup, `DELETE FROM episodes WHERE content_id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(cleanup, `DELETE FROM seasons WHERE content_id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(cleanup, `DELETE FROM media_items WHERE content_id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(cleanup, `DELETE FROM media_folders WHERE name = $1`, prefix)
	})
	library := insertID(`INSERT INTO media_folders(type,name,enabled) VALUES('mixed',$1,true) RETURNING id`, prefix)
	account := insertID(`INSERT INTO users (username, role) VALUES ($1, 'user') RETURNING id`, prefix+"-a")
	otherAccount := insertID(`INSERT INTO users (username, role) VALUES ($1, 'user') RETURNING id`, prefix+"-b")
	watcher, sibling, stranger := prefix+"-watcher", prefix+"-sibling", prefix+"-stranger"
	exec(`INSERT INTO user_profiles (id, user_id, name) VALUES ($1, $2, 'watcher'), ($3, $2, 'sibling')`, watcher, account, sibling)
	exec(`INSERT INTO user_profiles (id, user_id, name) VALUES ($1, $2, 'stranger')`, stranger, otherAccount)

	id := func(name string) string { return prefix + "-" + name }
	for _, name := range []string{"started", "no-duration", "finished", "untouched", "sibling-only", "stranger-only"} {
		exec(`INSERT INTO media_items(content_id,type,title,status,genres,year) VALUES($1,'movie',$1,'released','{}',2000)`, id(name))
		exec(`INSERT INTO media_item_libraries(content_id,media_folder_id) VALUES($1,$2)`, id(name), library)
	}
	exec(`INSERT INTO media_items(content_id,type,title,status,genres,year) VALUES($1,'series',$1,'released','{}',2000)`, id("series"))
	exec(`INSERT INTO media_item_libraries(content_id,media_folder_id) VALUES($1,$2)`, id("series"), library)
	exec(`INSERT INTO seasons(content_id,series_id,season_number) VALUES($1,$2,1)`, id("season"), id("series"))
	for number, name := range []string{"episode-started", "episode-untouched"} {
		exec(`INSERT INTO episodes(content_id,series_id,season_id,season_number,episode_number,title) VALUES($1,$2,$3,1,$4,$1)`,
			id(name), id("series"), id("season"), number+1)
		exec(`INSERT INTO episode_libraries(episode_id,media_folder_id) VALUES($1,$2)`, id(name), library)
	}

	watch := func(userID int, profile, name string, position, duration float64, completed bool) {
		t.Helper()
		exec(`INSERT INTO user_watch_progress (user_id, profile_id, media_item_id, position_seconds, duration_seconds, completed, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, NOW())`, userID, profile, id(name), position, duration, completed)
	}
	watch(account, watcher, "started", 600, 6000, false)
	watch(account, watcher, "no-duration", 45, 0, false)
	watch(account, watcher, "finished", 5900, 6000, true)
	watch(account, watcher, "episode-started", 300, 1500, false)
	// The other profiles are partway through titles the watcher never opened,
	// and at another point of one it did.
	watch(account, sibling, "sibling-only", 700, 6000, false)
	watch(account, sibling, "started", 1200, 6000, false)
	watch(otherAccount, stranger, "stranger-only", 800, 6000, false)

	items, episodes := catalog.NewItemRepository(pool), catalog.NewEpisodeRepository(pool)
	seasons, files := catalog.NewSeasonRepository(pool), scanner.NewFileRepository(pool)
	detail := catalog.NewDetailService(items, episodes, seasons, catalog.NewPersonRepository(pool), files)
	h := NewCatalogResourceHandler(NewItemsHandler(nil, items, episodes, seasons, nil, files, pgstore.NewPostgresProvider(pool), detail, nil))

	type point struct{ position, duration float64 }
	names := []string{
		"started", "no-duration", "finished", "untouched", "sibling-only", "stranger-only",
		"series", "episode-started", "episode-untouched",
	}
	for _, tc := range []struct {
		name    string
		userID  int
		profile string
		want    map[string]point
	}{
		{"the watcher", account, watcher, map[string]point{
			"started": {600, 6000}, "no-duration": {45, 0}, "episode-started": {300, 1500},
		}},
		{"another profile of the account", account, sibling, map[string]point{
			"started": {1200, 6000}, "sibling-only": {700, 6000},
		}},
		{"another account", otherAccount, stranger, map[string]point{"stranger-only": {800, 6000}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids := make([]string, len(names))
			for i, name := range names {
				ids[i] = id(name)
			}
			unknown := id("unknown")
			res, err := h.ItemCardsBatch(ctx, ItemViewer{
				Access:    catalog.AccessFilter{UserID: tc.userID, ProfileID: tc.profile},
				ProfileID: tc.profile, UserID: tc.userID,
			}, append(slices.Clone(ids), unknown))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(res.MissingIDs, []string{unknown}) {
				t.Fatalf("missing ids = %v, want only %s", res.MissingIDs, unknown)
			}
			if len(res.Items) != len(names) {
				t.Fatalf("got %d cards, want %d", len(res.Items), len(names))
			}
			for i, card := range res.Items {
				if card.Detail.ContentID != ids[i] {
					t.Fatalf("card %d is %s, want %s", i, card.Detail.ContentID, ids[i])
				}
				var got point
				if card.PositionSeconds != nil {
					got.position = *card.PositionSeconds
				}
				if card.DurationSeconds != nil {
					got.duration = *card.DurationSeconds
				}
				want, started := tc.want[names[i]]
				if got != want || (card.PositionSeconds != nil) != started || (card.DurationSeconds != nil) != (want.duration > 0) {
					t.Errorf("%s: position %v duration %v, want %+v", names[i], card.PositionSeconds, card.DurationSeconds, want)
				}
			}
		})
	}
}
