package guideprovider

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prairie-server/prairie-server/internal/guidegen"
	"github.com/prairie-server/prairie-server/internal/livetv"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/schedulesdirect"
	"github.com/prairie-server/prairie-server/internal/tv"
)

var errAway = errors.New("away")

// setup is everything a Reader asks, in memory.
type setup struct {
	channels              []Channel
	channelsErr, foundErr error
	gridErr               error
	grid                  *gracenote.GridResponse
	log                   bytes.Buffer
}

func (s *setup) Open(context.Context, livetv.GuideSourceConfig) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("an ordinary guide")), nil
}
func (s *setup) GuideChannels(context.Context) ([]Channel, error) { return s.channels, s.channelsErr }
func (s *setup) GuideSourceAt(context.Context, livetv.Secret) (string, error) {
	return "here", s.foundErr
}
func (s *setup) Grid(context.Context, gracenote.GridParams, time.Time, int) (*gracenote.GridResponse, error) {
	return s.grid, s.gridErr
}
func (s *setup) AssetURL(id string) string { return id }

// station is a Schedules Direct account with one lineup of one station.
type station struct{}

func (station) Token(context.Context, string, string) (string, error) {
	return "token", nil
}
func (station) AddLineup(context.Context, string, string) error { return nil }
func (station) Lineup(context.Context, string, string) (*schedulesdirect.LineupDetail, error) {
	return &schedulesdirect.LineupDetail{
		Map:      []schedulesdirect.LineupMapEntry{{Channel: "5.1", StationID: "10001"}},
		Stations: []schedulesdirect.Station{{StationID: "10001", Callsign: "KXAS", Name: "KXAS"}},
	}, nil
}
func (station) Schedules(context.Context, string, []schedulesdirect.ScheduleRequest) ([]schedulesdirect.StationSchedule, error) {
	return nil, nil
}
func (station) Programs(context.Context, string, []string) ([]schedulesdirect.ProgramDetail, error) {
	return nil, nil
}

func (s *setup) reader() *Reader {
	return &Reader{Next: s, Channels: s, Sources: s, SchedulesDirect: station{}, Gracenote: s, Logger: slog.New(slog.NewTextHandler(&s.log, nil)),
		Now: func() time.Time { return time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC) }}
}

var listings = GracenoteConfig(gracenote.GridParams{Country: "USA", PostalCode: "75001", LineupID: "X"}, 1)

func read(t *testing.T, r *Reader, cfg livetv.GuideSourceConfig) string {
	t.Helper()
	document, err := r.Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer document.Close()
	text, err := io.ReadAll(document)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestAnOrdinarySourceIsReadAsBefore(t *testing.T) {
	if got := read(t, new(setup).reader(), addressed("https://example.com/guide.xml", nil)); got != "an ordinary guide" {
		t.Errorf("read %q", got)
	}
}

func TestALineupIsReadAsXMLTV(t *testing.T) {
	s := &setup{
		channels: []Channel{{ID: "c1", Kind: tv.SourceKindTuner, Number: "5.1", Name: "Local 5"}},
		grid:     &gracenote.GridResponse{Channels: []gracenote.Channel{{ChannelID: "10001", CallSign: "KXAS", ChannelNo: "5.1"}}},
	}
	for name, cfg := range map[string]livetv.GuideSourceConfig{
		"Schedules Direct": SchedulesDirectConfig("someone", "hash", "X", 1), "Gracenote": listings,
	} {
		got := read(t, s.reader(), cfg)
		// The importer maps the channel by the name it has here.
		if !strings.Contains(got, `<channel id="10001"`) || !strings.Contains(got, "Local 5") {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestNewAsksTheRealProviders(t *testing.T) {
	r := New(&setup{}, &setup{}, &setup{}, slog.New(slog.DiscardHandler))
	if r.SchedulesDirect == nil || r.Gracenote == nil {
		t.Error("a provider is missing")
	}
}

func TestAFailedDownloadIsReported(t *testing.T) {
	request := &url.Error{Op: "Get", URL: "https://tvlistings.gracenote.com/api/grid?postalCode=75001", Err: errAway}
	for name, tc := range map[string]struct {
		setup setup
		cfg   livetv.GuideSourceConfig
		want  error
		log   string
	}{
		"no lineup":       {cfg: addressed(schedulesdirect.DefaultBaseURL+"/lineups/X", nil), want: livetv.ErrUpstreamDenied, log: "missing its lineup"},
		"refused":         {setup: setup{gridErr: &guidegen.RequestError{Message: "no such lineup"}}, cfg: listings, want: livetv.ErrUpstreamDenied, log: "no such lineup"},
		"unreachable":     {setup: setup{gridErr: request}, cfg: listings, want: livetv.ErrUpstreamUnavailable, log: "away"},
		"unusable":        {setup: setup{gridErr: errors.New("75001 is not JSON")}, cfg: listings, want: livetv.ErrUpstreamUnavailable, log: "not usable"},
		"no channel list": {setup: setup{channelsErr: errAway}, cfg: listings, want: errAway},
		"no source":       {setup: setup{foundErr: errAway}, cfg: listings, want: errAway},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := tc.setup.reader().Open(t.Context(), tc.cfg)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if log := tc.setup.log.String(); !strings.Contains(log, tc.log) || strings.Contains(log, "75001") {
				t.Errorf("logged %q", log)
			}
		})
	}
}

func TestWhichChannelsAreMatched(t *testing.T) {
	channels, keep := matchable([]Channel{
		{ID: "tuner", Kind: tv.SourceKindTuner, Number: "5.1", Name: "KXAS", StationID: "10001"},
		{ID: "playlist", Number: "1", Name: "News", Callsign: "NEWS"},
		{ID: "mapped", Kind: tv.SourceKindTuner, GuideSourceID: "here", GuideKey: "10002"},
		{ID: "by hand", Kind: tv.SourceKindTuner, StationID: "10001", GuideSourceID: "here", GuideKey: "10003", GuideMatch: livetv.GuideMatchOverride},
		{ID: "by hand elsewhere", GuideSourceID: "there", GuideKey: "x", GuideMatch: livetv.GuideMatchOverride},
		{ID: "off", GuideSourceID: "here", GuideKey: "10004", GuideMatch: livetv.GuideMatchOff},
	}, "here")
	want := []guidegen.Channel{
		{ID: "tuner", Number: "5.1", Name: "KXAS", StationID: "10001"},
		{ID: "playlist", Number: "1", Name: "News", Callsign: "NEWS", NameOnly: true},
		{ID: "mapped"},
		{ID: "by hand", StationID: "10003"},
	}
	if !reflect.DeepEqual(channels, want) {
		t.Errorf("channels %+v", channels)
	}
	if !reflect.DeepEqual(keep, []string{"10002", "10003"}) {
		t.Errorf("keep %v", keep)
	}
}
