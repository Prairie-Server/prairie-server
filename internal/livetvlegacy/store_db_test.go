package livetvlegacy

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prairie-server/prairie-server/internal/dvr"
)

// livetvTestStore returns a store on a private copy of the livetv tables.
func livetvTestStore(t *testing.T) *PgStore {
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
	schema := pgx.Identifier{fmt.Sprintf("livetv_%d", time.Now().UnixNano())}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	})
	for _, table := range []string{"livetv_tuners", "livetv_channels", "livetv_sessions", "livetv_recordings"} {
		if _, err := admin.Exec(t.Context(), "CREATE TABLE "+schema+"."+table+" (LIKE public."+table+" INCLUDING ALL)"); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return NewPgStore(pool)
}

func TestEncryptedChannelStoreDB(t *testing.T) {
	store := livetvTestStore(t)
	ctx := t.Context()
	tuner, err := store.CreateTuner(ctx, &Tuner{Type: TunerTypeHDHomeRun, DeviceID: "d1", BaseURL: "http://192.0.2.10", TunerCount: 4, Status: "ready"})
	if err != nil {
		t.Fatal(err)
	}
	lineup := func(locked bool) []Channel {
		turning := Channel{TunerID: tuner.ID, Number: "104.1", Callsign: "TURNING", Name: "TURNING", Enabled: true, StreamURL: "http://192.0.2.10/auto/v104.1", VideoCodec: "HEVC", AudioCodec: "AC4"}
		if locked {
			turning.StreamURL, turning.Encrypted = "", true
		}
		return []Channel{turning, {TunerID: tuner.ID, Number: "133.1", Callsign: "OPEN", Name: "OPEN", Enabled: true, StreamURL: "http://192.0.2.10/auto/v133.1"}}
	}
	scan := func(locked bool) map[string]Channel {
		t.Helper()
		if err := store.ReplaceChannelsForTuner(ctx, tuner.ID, lineup(locked)); err != nil {
			t.Fatal(err)
		}
		channels, err := store.ListChannels(ctx, tuner.ID)
		if err != nil {
			t.Fatal(err)
		}
		byNumber := map[string]Channel{}
		for _, ch := range channels {
			byNumber[ch.Number] = ch
		}
		return byNumber
	}

	before := scan(false)
	for i, number := range []string{"104.1", "133.1"} {
		if _, err := store.CreateSession(ctx, SessionCreate{ChannelID: before[number].ID, TunerID: tuner.ID, TunerIndex: i, UserID: 1}); err != nil {
			t.Fatal(err)
		}
	}
	after := scan(true)
	if len(after) != 2 || after["104.1"].ID != before["104.1"].ID || !after["104.1"].Encrypted || after["133.1"].Encrypted {
		t.Fatalf("channels after the rescan = %+v, want 104.1 kept and encrypted", after)
	}
	released, err := store.ReleaseEncryptedChannelSessions(ctx, tuner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(released) != 1 || released[0].ChannelID != before["104.1"].ID {
		t.Fatalf("released = %+v, want only the encrypted channel's session", released)
	}

	for program, lastError := range map[string]string{"retry": ErrChannelEncrypted.Error(), "keep": "ffmpeg exited"} {
		if _, err := store.db.Exec(ctx, `INSERT INTO livetv_recordings
			(id, program_id, channel_id, series_rule_id, user_id, status, start_at, stop_at, title, last_error)
			VALUES ($1, $1, $2, 'rule', 1, 'failed', now(), now() + interval '1 hour', 'News', $3)`,
			program, before["104.1"].ID, lastError); err != nil {
			t.Fatal(err)
		}
	}
	pairs, err := store.ListActiveRecordingPairs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pairs[dvr.PairKey("keep", "rule")]; !ok || len(pairs) != 1 {
		t.Fatalf("pairs = %v, want only the recording that failed for another reason", pairs)
	}
}
