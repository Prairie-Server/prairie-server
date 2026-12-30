package guidegen

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/schedulesdirect"
)

func TestHelpers(t *testing.T) {
	if got := normalizeChannelNumber("005.1"); got != "5.1" {
		t.Fatalf("normalizeChannelNumber = %q", got)
	}
	if got := normalizeChannelNumber(""); got != "0" {
		t.Fatalf("empty channel = %q", got)
	}
	dates := scheduleDates(time.Date(2026, 7, 25, 12, 0, 0, 0, time.UTC), 2)
	if len(dates) != 2 || dates[0] != "2026-07-25" || dates[1] != "2026-07-26" {
		t.Fatalf("dates = %v", dates)
	}
	if seriesID("EP012801050074", "Blue Bloods") != "ep01280105" {
		t.Fatalf("series id from program")
	}
	if seriesID("X", "Evening News") != "evening-news" {
		t.Fatalf("series id from title")
	}
	if got := SeriesIDFromTitle(" Evening  News "); got != "evening-news" {
		t.Fatalf("SeriesIDFromTitle = %q", got)
	}
	if got := uniqueStrings([]string{"", "a", "a", "b"}); len(got) != 2 {
		t.Fatalf("uniqueStrings = %v", got)
	}
}

var errBoom = errors.New("boom")

// fakeSD fails the call named in fail, and records the calls it gets.
type fakeSD struct {
	fail  string
	err   error
	calls []string
	reqs  []schedulesdirect.ScheduleRequest
	ids   []string
}

func (f *fakeSD) call(name string) error {
	f.calls = append(f.calls, name)
	if f.fail == name {
		return f.err
	}
	return nil
}

func (f *fakeSD) Token(context.Context, string, string) (string, error) { return "t", f.call("token") }
func (f *fakeSD) AddLineup(context.Context, string, string) error       { return f.call("add") }

func (f *fakeSD) Lineup(context.Context, string, string) (*schedulesdirect.LineupDetail, error) {
	return &schedulesdirect.LineupDetail{}, f.call("lineup")
}

func (f *fakeSD) Schedules(_ context.Context, _ string, reqs []schedulesdirect.ScheduleRequest) ([]schedulesdirect.StationSchedule, error) {
	f.reqs = reqs
	at := time.Date(2026, 7, 25, 20, 0, 0, 0, time.UTC)
	return []schedulesdirect.StationSchedule{
		{StationID: "S1", Programs: []schedulesdirect.ScheduleProgram{
			{ProgramID: "EP012801050074", AirDateTime: at.Format(time.RFC3339), Duration: 3600},
			{ProgramID: "EP012801050074", AirDateTime: at.Add(time.Hour).Format(time.RFC3339), Duration: 3600},
		}},
		{StationID: "S2", Code: 7100, Programs: []schedulesdirect.ScheduleProgram{{ProgramID: "SKIPPED"}}},
	}, f.call("schedules")
}

func (f *fakeSD) Programs(_ context.Context, _ string, ids []string) ([]schedulesdirect.ProgramDetail, error) {
	f.ids = ids
	return []schedulesdirect.ProgramDetail{{ProgramID: "EP012801050074"}}, f.call("programs")
}

var stationChannels = []Channel{{ID: "a", StationID: "S1"}, {ID: "b", StationID: "S1"}, {ID: "c", StationID: "S2"}, {ID: "none", Number: "99", Callsign: "ZZZZ"}}

func sdRequest() SchedulesDirectRequest {
	return SchedulesDirectRequest{LineupID: "L", Now: time.Date(2026, 7, 25, 12, 0, 0, 0, time.UTC), Days: 2}
}

func TestSchedulesDirect(t *testing.T) {
	client := &fakeSD{}
	var got []Match
	programs, err := SchedulesDirect(context.Background(), client, sdRequest(), stationChannels, func(m []Match) error {
		got = m
		client.calls = append(client.calls, "matched")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []Match{{ChannelID: "a", StationID: "S1"}, {ChannelID: "b", StationID: "S1"}, {ChannelID: "c", StationID: "S2"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("matches = %v", got)
	}
	if want := []string{"token", "add", "lineup", "matched", "schedules", "programs"}; !reflect.DeepEqual(client.calls, want) {
		t.Fatalf("calls = %v", client.calls)
	}
	if len(client.reqs) != 2 || len(client.reqs[0].Date) != 2 {
		t.Fatalf("each station should be asked for once, for two days: %v", client.reqs)
	}
	if !reflect.DeepEqual(client.ids, []string{"EP012801050074"}) {
		t.Fatalf("program ids = %v", client.ids)
	}
	if len(programs) != 2 {
		t.Fatalf("programs = %v", programs)
	}
	for _, p := range programs {
		// Channels a and b share station S1; the last one gets its programs.
		if p.ChannelID != "b" || p.SeriesID != "ep01280105" || p.Genres == nil || p.Stop.Sub(p.Start) != time.Hour {
			t.Fatalf("program = %+v", p)
		}
	}
}

func TestSchedulesDirectErrors(t *testing.T) {
	keep := func([]Match) error { return nil }
	for _, call := range []string{"token", "add", "lineup", "schedules", "programs"} {
		_, err := SchedulesDirect(context.Background(), &fakeSD{fail: call, err: errBoom}, sdRequest(), stationChannels, keep)
		if !errors.Is(err, errBoom) {
			t.Errorf("%s: %v", call, err)
		}
		var reqErr *RequestError
		_, err = SchedulesDirect(context.Background(), &fakeSD{fail: call, err: schedulesdirect.APIError{Code: 4003, Message: "bad login"}}, sdRequest(), stationChannels, keep)
		if !errors.As(err, &reqErr) || !strings.Contains(reqErr.Error(), "bad login") {
			t.Errorf("%s: API error should be a RequestError, got %v", call, err)
		}
	}
	var reqErr *RequestError
	if _, err := SchedulesDirect(context.Background(), &fakeSD{}, sdRequest(), nil, keep); !errors.As(err, &reqErr) {
		t.Errorf("no matches: %v", err)
	}
	client := &fakeSD{}
	if _, err := SchedulesDirect(context.Background(), client, sdRequest(), stationChannels, func([]Match) error { return errBoom }); !errors.Is(err, errBoom) || client.reqs != nil {
		t.Errorf("a failed save should stop before downloading: %v", err)
	}
}

type fakeGrid struct {
	starts []time.Time
	failAt int
	nilAt  int
}

func (f *fakeGrid) AssetURL(id string) string { return id }

func (f *fakeGrid) Grid(_ context.Context, _ gracenote.GridParams, start time.Time, _ int) (*gracenote.GridResponse, error) {
	f.starts = append(f.starts, start)
	switch len(f.starts) {
	case f.failAt:
		return nil, errBoom
	case f.nilAt:
		return nil, nil
	}
	ev := gracenote.Event{StartTime: start.Format(time.RFC3339), EndTime: start.Add(time.Hour).Format(time.RFC3339)}
	ev.Program.Title = "News"
	return &gracenote.GridResponse{Channels: []gracenote.Channel{
		{ChannelID: " S1 ", Thumbnail: "//zap2it.tmsimg.com/logo.png", Events: []gracenote.Event{ev}},
		{ChannelID: "other", Events: []gracenote.Event{ev}},
	}}, nil
}

func TestGracenote(t *testing.T) {
	now := time.Date(2026, 7, 25, 12, 34, 0, 0, time.UTC)
	windows := 24 / gracenote.DefaultGridHours
	client := &fakeGrid{nilAt: 2}
	var got []Match
	programs, err := Gracenote(context.Background(), client, gracenote.GridParams{}, now, 1, stationChannels, func(m []Match) error {
		if len(client.starts) != 1 {
			t.Errorf("matched after %d downloads", len(client.starts))
		}
		got = m
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].LogoURL == "" || got[2].LogoURL != "" {
		t.Fatalf("matches = %+v", got)
	}
	if len(client.starts) != windows || !client.starts[0].Equal(now.Truncate(time.Hour)) || client.starts[1].Sub(client.starts[0]) != gracenote.DefaultGridHours*time.Hour {
		t.Fatalf("windows = %v", client.starts)
	}
	if len(programs) != windows-1 || programs[0].ChannelID != "b" {
		t.Fatalf("programs = %+v", programs)
	}
}

func TestGracenoteErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	keep := func([]Match) error { return nil }
	run := func(failAt int, channels []Channel, matched func([]Match) error) error {
		_, err := Gracenote(ctx, &fakeGrid{failAt: failAt}, gracenote.GridParams{}, time.Now(), 1, channels, matched)
		return err
	}
	var reqErr *RequestError
	if err := run(0, nil, keep); !errors.As(err, &reqErr) {
		t.Errorf("no matches: %v", err)
	}
	for _, failAt := range []int{1, 2} {
		if err := run(failAt, stationChannels, keep); !errors.Is(err, errBoom) {
			t.Errorf("download %d: %v", failAt, err)
		}
	}
	if err := run(0, stationChannels, func([]Match) error { return errBoom }); !errors.Is(err, errBoom) {
		t.Errorf("failed save: %v", err)
	}
	cancel()
	if err := run(0, stationChannels, keep); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
