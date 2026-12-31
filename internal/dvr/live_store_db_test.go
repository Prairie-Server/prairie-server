package dvr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// liveFixture is a tuned channel with one program on it, all of its own.
type liveFixture struct {
	pool    *pgxpool.Pool
	store   *LiveStore
	guide   *LiveGuide
	source  string
	channel string
	program string
	start   time.Time
}

func newLiveFixture(t *testing.T) liveFixture {
	t.Helper()
	url := os.Getenv("PRAIRIE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PRAIRIE_TEST_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	id := fmt.Sprintf("dvr-%d", time.Now().UnixNano())
	f := liveFixture{
		pool: pool, store: NewLiveStore(pool), guide: NewLiveGuide(pool),
		source: id + "-source", channel: id + "-channel", program: id + "-program",
		start: time.Now().Add(time.Hour).UTC().Truncate(time.Second),
	}
	t.Cleanup(func() {
		for query, arg := range map[string]string{
			`DELETE FROM dvr_recordings WHERE channel_id = $1`:   f.channel,
			`DELETE FROM dvr_series_rules WHERE channel_id = $1`: f.channel,
			`DELETE FROM tv_epg_programs WHERE channel_id = $1`:  f.channel,
			`DELETE FROM tv_channels WHERE id = $1`:              f.channel,
			`DELETE FROM tv_sources WHERE id = $1`:               f.source,
		} {
			if _, err := pool.Exec(context.Background(), query, arg); err != nil {
				t.Error(err)
			}
		}
	})
	f.exec(t, `INSERT INTO tv_sources (id, kind, name) VALUES ($1, 'tuner', 'Tuner')`, f.source)
	f.exec(t, `INSERT INTO tv_channels (id, source_id, source_channel_id, number, name) VALUES ($1, $2, '5.1', '5.1', 'KSTP')`,
		f.channel, f.source)
	f.exec(t, `INSERT INTO tv_epg_programs
			(id, channel_id, start_at, end_at, title, subtitle, season_number, episode_number, is_new, origin, external_ids)
		VALUES ($1, $2, $3, $4, 'Evening News', 'Monday', 3, 7, true, 'xmltv', '{"dd_progid": "EP012345670012"}')`,
		f.program, f.channel, f.start, f.start.Add(time.Hour))
	return f
}

func (f liveFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f liveFixture) recording(ruleID string) *Recording {
	return &Recording{
		ProgramID: f.program, ChannelID: f.channel, SeriesRuleID: ruleID, Status: StatusScheduled,
		Start: f.start, Stop: f.start.Add(time.Hour), Title: "Evening News",
	}
}

func TestLiveGuideReadsTunedChannelsDB(t *testing.T) {
	f := newLiveFixture(t)
	ctx := t.Context()
	program, err := f.guide.Program(ctx, f.program)
	if err != nil || program == nil {
		t.Fatalf("program = %v, %v", program, err)
	}
	if program.SeriesID != "EP01234567" || !program.IsNew || !program.Start.Equal(f.start) || program.ChannelID != f.channel {
		t.Fatalf("program = %+v", program)
	}
	upcoming, err := f.guide.UpcomingPrograms(ctx, f.start.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range upcoming {
		found = found || p.ID == f.program
	}
	if !found {
		t.Fatal("the program is not among the upcoming ones")
	}
	if source, err := f.guide.SourceOf(ctx, f.channel); err != nil || source != f.source {
		t.Fatalf("source = %q, %v", source, err)
	}
	if channel, err := f.guide.Channel(ctx, f.channel); err != nil || channel.Encrypted {
		t.Fatalf("channel = %+v, %v", channel, err)
	}
	f.exec(t, `UPDATE tv_channels SET unsupported_reason = 'drm' WHERE id = $1`, f.channel)
	if channel, err := f.guide.Channel(ctx, f.channel); err != nil || !channel.Encrypted {
		t.Fatalf("a channel the lineup marks = %+v, %v", channel, err)
	}
	if _, err := f.guide.Channel(ctx, f.channel+"-none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown channel = %v", err)
	}
}

func TestLiveStoreKeepsARecordingDB(t *testing.T) {
	f := newLiveFixture(t)
	ctx := t.Context()
	rec, err := f.store.CreateRecording(ctx, f.recording(""))
	if err != nil {
		t.Fatal(err)
	}
	var subtitle, number, name string
	var season, episode int
	if err := f.pool.QueryRow(ctx, `SELECT subtitle, season_number, episode_number, channel_number, channel_name
		FROM dvr_recordings WHERE id = $1`, rec.ID).Scan(&subtitle, &season, &episode, &number, &name); err != nil {
		t.Fatal(err)
	}
	if subtitle != "Monday" || season != 3 || episode != 7 || number != "5.1" || name != "KSTP" {
		t.Fatalf("copied %q %d %d %q %q", subtitle, season, episode, number, name)
	}

	// The guide and the lineup move on; the recording stays.
	f.exec(t, `DELETE FROM tv_epg_programs WHERE id = $1`, f.program)
	rec.Status, rec.Path = StatusRecording, "/dvr/news.ts"
	if _, err := f.store.UpdateRecording(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if got, err := f.store.CancelRecording(ctx, rec.ID); err != nil || got.Status != StatusCancelled {
		t.Fatalf("cancelled = %+v, %v", got, err)
	}
	if got, err := f.store.UpdateRecording(ctx, rec); err != nil || got.Status != StatusCancelled || got.Path != "/dvr/news.ts" {
		t.Fatalf("an update after the cancel = %+v, %v", got, err)
	}
	if got, err := f.store.GetRecording(ctx, rec.ID+"-none"); err != nil || got != nil {
		t.Fatalf("an unknown recording = %+v, %v", got, err)
	}
}

func TestARuleRecordsAnAiringOnceDB(t *testing.T) {
	f := newLiveFixture(t)
	ctx := t.Context()
	rule, err := f.store.CreateSeriesRule(ctx, &SeriesRule{SeriesID: "EP01234567", ChannelID: &f.channel, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := f.store.CreateRecording(ctx, f.recording(rule.ID))
	if err != nil {
		t.Fatal(err)
	}
	// A guide update can give the same airing a new id.
	again := f.recording(rule.ID)
	again.ProgramID += "-renamed"
	if _, err := f.store.CreateRecording(ctx, again); !errors.Is(err, ErrAlreadyScheduled) {
		t.Fatalf("the same airing again = %v", err)
	}
	if _, err := f.store.CancelRecording(ctx, rec.ID); err != nil {
		t.Fatal(err)
	}
	pairs, err := f.store.ListActiveRecordingPairs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pairs[PairKey(f.program, rule.ID)]; !ok {
		t.Fatal("a cancelled airing would be scheduled again")
	}

	if err := f.store.DeleteSeriesRule(ctx, rule.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := f.store.GetRecording(ctx, rec.ID); err != nil || got == nil || got.SeriesRuleID != "" {
		t.Fatalf("the recording of a deleted rule = %+v, %v", got, err)
	}
	if err := f.store.DeleteSeriesRule(ctx, rule.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting it again = %v", err)
	}
}
