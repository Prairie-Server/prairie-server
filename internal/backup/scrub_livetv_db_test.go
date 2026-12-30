package backup

import (
	"slices"
	"strings"
	"testing"
)

// A restore onto a server without the backup's Live TV setup keeps the lineup
// but none of its addresses or logins, turns the guide source off, and reports
// the channels in one line however many there are.
func TestScrubClearsLiveTVAddressesAndLoginsDB(t *testing.T) {
	pool, _ := testDB(t)
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, sql := range []string{
		`DELETE FROM livetv_channels`, `DELETE FROM livetv_tuners`, `DELETE FROM livetv_guide_sources`,
		`INSERT INTO livetv_guide_sources (id, type, display_name, enabled, last_error, config_json)
			VALUES ('g', 'schedulesdirect', 'Guide', true, 'Get "http://guide/x?key=k"', '{"username": "u", "password_sha1": "p"}')`,
		`INSERT INTO livetv_tuners (id, type, device_id, discover_url, base_url, last_error)
			VALUES ('t', 'hdhomerun', 'dev', 'http://tuner/discover.json', 'http://tuner', 'get http://tuner/lineup.json')`,
		`INSERT INTO livetv_channels (id, tuner_id, number, stream_url)
			VALUES ('c1', 't', '1.1', 'http://tuner/1'), ('c2', 't', '1.2', 'http://tuner/2')`,
	} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	var result CarriedCredentials
	for _, table := range secretTablesHandled(secretScrubbed) {
		if !strings.HasPrefix(table.name, "livetv_") {
			continue
		}
		if err := table.scrubInto(ctx, tx, "[]", &result); err != nil {
			t.Fatalf("%s: %v", table.name, err)
		}
	}
	var got string
	if err := tx.QueryRow(ctx, `SELECT concat_ws('|', g.config_json, g.enabled, t.device_id, t.discover_url, t.base_url, g.last_error, t.last_error,
			(SELECT string_agg(id || '=' || stream_url, ',' ORDER BY id) FROM livetv_channels))
		FROM livetv_guide_sources g, livetv_tuners t`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "{}|f|dev|||||c1=,c2="; got != want {
		t.Errorf("after the restore: %s, want %s", got, want)
	}
	slices.Sort(result.Cleared)
	want := []string{"2 Live TV channel addresses (add their tuners again)", "Live TV guide source g 'Guide'", "Live TV tuner t 'dev'"}
	if !slices.Equal(result.Cleared, want) {
		t.Errorf("reported cleared %q, want %q", result.Cleared, want)
	}
}
