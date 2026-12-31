package carryover

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/livetv/epg"
	"github.com/prairie-server/prairie-server/internal/livetv/guideprovider"
	"github.com/prairie-server/prairie-server/internal/livetv/sourcestore"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy"
	"github.com/prairie-server/prairie-server/internal/secret"
	"github.com/prairie-server/prairie-server/internal/tv"
)

// ownTuner shows the copier one tuner only: other tests share the database.
type ownTuner struct {
	*livetvlegacy.PgStore
	id string
}

func (o ownTuner) ListTuners(ctx context.Context) ([]livetvlegacy.Tuner, error) {
	all, err := o.PgStore.ListTuners(ctx)
	for _, tuner := range all {
		if tuner.ID == o.id {
			return []livetvlegacy.Tuner{tuner}, err
		}
	}
	return nil, err
}

func (o ownTuner) ListGuideSources(ctx context.Context, enabledOnly bool) ([]livetvlegacy.GuideSource, error) {
	all, err := o.PgStore.ListGuideSources(ctx, enabledOnly)
	for _, source := range all {
		if source.ID == o.id {
			return []livetvlegacy.GuideSource{source}, err
		}
	}
	return nil, err
}

// open is a ledger that no other test's end closes.
type open struct{ PgLedger }

func (open) Finished(context.Context) (bool, error) { return false, nil }
func (open) Finish(context.Context) error           { return nil }

func (open) GuidesFinished(context.Context) (bool, error) { return false, nil }
func (open) FinishGuides(context.Context) error           { return nil }

func TestAnOldSetupIsCarriedOverDB(t *testing.T) {
	url := os.Getenv("PRAIRIE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PRAIRIE_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cipher, err := secret.New([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	unique := time.Now().UnixNano()
	id := fmt.Sprintf("carryover-%d", unique)
	address := fmt.Sprintf("http://10.%d.%d.%d", unique>>8&0xff, unique>>16&0xff, unique>>24&0xff)
	exec(`INSERT INTO livetv_tuners (id, device_id, base_url, model, tuner_count) VALUES ($1, $1, $2, 'HDHR5-4US', 4)`, id, address)
	exec(`INSERT INTO livetv_guide_sources (id, type, display_name, config_json) VALUES ($1, 'schedules_direct', 'Lineup',
		jsonb_build_object('username', 'someone', 'password_sha1', 'hashed-password', 'lineup', $1::text))`, id)
	var sourceID, guideID string
	t.Cleanup(func() {
		for _, query := range []string{
			`DELETE FROM livetv_carryover WHERE legacy_id LIKE $1 || '%'`,
			`DELETE FROM livetv_tuners WHERE id = $1`,
			`DELETE FROM livetv_guide_sources WHERE id = $1`,
		} {
			if _, err := pool.Exec(ctx, query, id); err != nil {
				t.Error(err)
			}
		}
		if _, err := pool.Exec(ctx, `DELETE FROM tv_sources WHERE id = $1`, sourceID); err != nil {
			t.Error(err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM tv_epg_sources WHERE id::text = $1`, guideID); err != nil {
			t.Error(err)
		}
	})
	exec(`INSERT INTO livetv_channels (id, tuner_id, number, name, enabled, number_override, stream_url) VALUES
		($1 || '-a', $1, '5.1', 'KXAS', true, '50', $2 || ':5004/auto/v5.1'),
		($1 || '-b', $1, '8.1', 'WFAA', false, NULL, $2 || ':5004/auto/v8.1')`, id, address)

	exec(`UPDATE livetv_channels SET guide_station_id = '10001' WHERE id = $1 || '-a'`, id)

	store, guides := sourcestore.New(pool, cipher), epg.NewStore(pool, cipher)
	ledger := PgLedger{Pool: pool, Cipher: cipher}
	copier := &Copier{
		Legacy: ownTuner{livetvlegacy.NewPgStore(pool), id}, Sources: store, Channels: tv.NewRepository(pool),
		Guides: guides, Ledger: open{ledger}, Lock: PgLock(pool),
		LiveOn: func(context.Context) (bool, error) { return false, nil }, Log: slog.New(slog.DiscardHandler),
	}
	run := func() {
		t.Helper()
		if err := copier.Run(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	type row struct {
		number  string
		enabled bool
	}
	channels := func() map[string]row {
		t.Helper()
		list, err := store.ListSourceChannels(ctx, sourceID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]row{}
		for _, c := range list {
			full, err := copier.Channels.GetChannel(ctx, c.ID)
			if err != nil {
				t.Fatal(err)
			}
			out[full.Name] = row{full.Number, full.Enabled}
		}
		return out
	}

	run()
	copied, err := ledger.Tuners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sourceID = copied[id].SourceID
	if sourceID == "" || copied[id].Address != address {
		t.Fatalf("recorded %+v", copied[id])
	}
	var stored string
	if err := pool.QueryRow(ctx, `SELECT copied::text FROM livetv_carryover WHERE kind = 'tuner' AND legacy_id = $1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, address) {
		t.Error("the tuner's address is stored in the clear")
	}
	if got := channels(); len(got) != 2 || got["KXAS"] != (row{"50", true}) || got["WFAA"] != (row{"8.1", false}) {
		t.Fatalf("carried over %+v", got)
	}

	copiedGuides, err := ledger.Guides(ctx)
	if err != nil {
		t.Fatal(err)
	}
	guideID = copiedGuides[id].SourceID
	guide, err := guides.GetGuideSource(ctx, guideID)
	if err != nil {
		t.Fatalf("the guide source %+v: %v", copiedGuides[id], err)
	}
	if guide.Name != "Lineup" || !guide.Enabled || copiedGuides[id].ConfigUnknown {
		t.Errorf("guide source %+v, recorded %+v", guide, copiedGuides[id])
	}
	if err := pool.QueryRow(ctx, `SELECT copied::text FROM livetv_carryover WHERE kind = 'guide' AND legacy_id = $1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, copiedGuides[id].Config) || strings.Contains(stored, "hashed-password") {
		t.Error("the guide source's sign-in is stored in the clear")
	}
	stations, err := ledger.Stations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	live, err := guideprovider.PgChannels{Pool: pool}.GuideChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range live {
		if c.ID == stations[id+"-a"].ChannelID {
			found = c.StationID == "10001" && c.Number == "50" && c.Kind == tv.SourceKindTuner
		}
	}
	if !found {
		t.Errorf("the station %+v is not found for its channel", stations[id+"-a"])
	}

	// A later change on the old page is passed on; the rest stays.
	exec(`UPDATE livetv_guide_sources SET enabled = false WHERE id = $1`, id)
	exec(`UPDATE livetv_channels SET enabled = true WHERE id = $1 || '-b'`, id)
	run()
	if got := channels(); got["KXAS"] != (row{"50", true}) || got["WFAA"] != (row{"8.1", true}) {
		t.Errorf("after a change on the old page %+v", got)
	}
	if guide, err = guides.GetGuideSource(ctx, guideID); err != nil || guide.Enabled || guide.Name != "Lineup" {
		t.Errorf("the guide source after a change on the old page: %+v, %v", guide, err)
	}
	again, err := ledger.Tuners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again[id].SourceID != sourceID {
		t.Errorf("a second source %q beside %q", again[id].SourceID, sourceID)
	}
}
