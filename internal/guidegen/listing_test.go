package guidegen

import (
	"context"
	"encoding/xml"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/schedulesdirect"
)

// lineupSD serves a lineup, or none when detail is nil.
type lineupSD struct {
	fakeSD
	detail *schedulesdirect.LineupDetail
}

func (f *lineupSD) Lineup(context.Context, string, string) (*schedulesdirect.LineupDetail, error) {
	return f.detail, f.call("lineup")
}

func abcLineup() *schedulesdirect.LineupDetail {
	return &schedulesdirect.LineupDetail{
		Map: []schedulesdirect.LineupMapEntry{
			{Channel: "5.1", StationID: "S1"}, {Channel: "105.1", StationID: "S1"}, {Channel: "7.1", StationID: "S2"},
		},
		Stations: []schedulesdirect.Station{
			{StationID: "S1", Callsign: "WABC", Name: "WABC (ABC)"},
			{StationID: " S1 ", Callsign: "again"},
			{StationID: ""},
			{StationID: "S2", Callsign: "WXYZ", Name: "WXYZ"},
		},
	}
}

func TestSchedulesDirectListing(t *testing.T) {
	client := &lineupSD{detail: abcLineup()}
	channels := []Channel{
		{ID: "a", Number: "5.1", Name: "Local 5"},
		{ID: "b", Number: "99", Name: "Elsewhere", StationID: "S1"},
		{ID: "c", Number: "88", Name: "Nowhere", StationID: "GONE"},
	}
	listing, err := SchedulesDirectListing(context.Background(), client, sdRequest(), channels, []string{"S2", "GONE"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []Station{{ID: "S1", Number: "5.1", Callsign: "WABC", Name: "WABC (ABC)"}, {ID: "S2", Number: "7.1", Callsign: "WXYZ", Name: "WXYZ"}}; !reflect.DeepEqual(listing.Stations, want) {
		t.Fatalf("stations = %+v", listing.Stations)
	}
	if want := []Match{{ChannelID: "a", StationID: "S1"}, {ChannelID: "b", StationID: "S1"}}; !reflect.DeepEqual(listing.Matches, want) {
		t.Fatalf("matches = %+v", listing.Matches)
	}
	if len(client.reqs) != 2 {
		t.Fatalf("a matched and a kept station should both be asked for: %v", client.reqs)
	}
	if len(listing.Programs) != 2 || listing.Programs[0].ChannelID != "S1" {
		t.Fatalf("programs = %+v", listing.Programs)
	}
}

func TestListingWithoutMatches(t *testing.T) {
	client := &lineupSD{detail: abcLineup()}
	listing, err := SchedulesDirectListing(context.Background(), client, sdRequest(), nil, nil)
	if err != nil || len(listing.Stations) != 2 || len(listing.Programs) != 0 || client.reqs != nil {
		t.Fatalf("listing = %+v, err = %v, requests = %v", listing, err, client.reqs)
	}
	if listing, err = SchedulesDirectListing(context.Background(), &lineupSD{}, sdRequest(), nil, nil); err != nil || len(listing.Stations) != 0 {
		t.Fatalf("no lineup: %+v, %v", listing, err)
	}
	if _, err = SchedulesDirectListing(context.Background(), &lineupSD{fakeSD: fakeSD{fail: "lineup", err: errBoom}}, sdRequest(), nil, nil); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestGracenoteListing(t *testing.T) {
	now := time.Date(2026, 7, 25, 12, 34, 0, 0, time.UTC)
	listing, err := GracenoteListing(context.Background(), &fakeGrid{}, gracenote.GridParams{}, now, 1, []Channel{{ID: "a", StationID: "S1"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Stations) != 2 || listing.Stations[0].ID != "S1" || !strings.Contains(listing.Stations[0].LogoURL, "logo.png") {
		t.Fatalf("stations = %+v", listing.Stations)
	}
	if len(listing.Matches) != 1 || len(listing.Programs) == 0 {
		t.Fatalf("listing = %+v", listing)
	}
	for _, p := range listing.Programs {
		if p.ChannelID != "S1" {
			t.Fatalf("a station nothing asked for has programs: %+v", p)
		}
	}
	if listing, err = GracenoteListing(context.Background(), &fakeGrid{}, gracenote.GridParams{}, now, 1, nil, nil); err != nil || len(listing.Programs) != 0 {
		t.Fatalf("no matches: %+v, %v", listing, err)
	}
	if listing, err = GracenoteListing(context.Background(), &fakeGrid{nilAt: 1}, gracenote.GridParams{}, now, 1, nil, nil); err != nil || len(listing.Stations) != 0 {
		t.Fatalf("no grid: %+v, %v", listing, err)
	}
	if _, err = GracenoteListing(context.Background(), &fakeGrid{failAt: 1}, gracenote.GridParams{}, now, 1, nil, nil); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestNameOnlyChannelsIgnoreTheirNumber(t *testing.T) {
	detail := abcLineup()
	grid := []gracenote.Channel{{ChannelID: "S1", ChannelNo: "5.1", CallSign: "WABC"}}
	for name, tc := range map[string]struct {
		ch   Channel
		want string
	}{
		"number":   {Channel{Number: "5.1", Name: "Movies"}, "S1"},
		"playlist": {Channel{Number: "5.1", Name: "Movies", NameOnly: true}, ""},
		"callsign": {Channel{Number: "9", Name: "WABC", NameOnly: true}, "S1"},
	} {
		if got := resolveGuideStationID(tc.ch, detail); got != tc.want {
			t.Errorf("%s: Schedules Direct station = %q, want %q", name, got, tc.want)
		}
		if got := resolveXMLSyncStationID(tc.ch, grid); got != tc.want {
			t.Errorf("%s: Gracenote station = %q, want %q", name, got, tc.want)
		}
	}
}

func TestWriteXMLTV(t *testing.T) {
	at := time.Date(2026, 7, 25, 20, 0, 0, 0, time.UTC)
	listing := Listing{
		Stations: []Station{
			{ID: "S1", Number: "5.1", Callsign: "WABC", Name: "W-ABC", LogoURL: "https://example.com/a.png"},
			{ID: "S2", Name: "Local 5"},
			{ID: "S3"},
		},
		Matches: []Match{{ChannelID: "a", StationID: "S1"}, {ChannelID: "b", StationID: "S1"}, {ChannelID: "c", StationID: "S1"}, {ChannelID: "blank", StationID: "S1"}},
		Programs: []Program{
			{
				ChannelID: "S1", ExternalID: "EP012345670012:" + at.Format(time.RFC3339), Start: at, Stop: at.Add(time.Hour),
				Title: "Tom & Jerry", Subtitle: "Pilot", Description: "One.", Season: new(2), Episode: new(5),
				Genres: []string{"Comedy", " "}, ImageURL: "https://example.com/p.png", IsNew: true, IsLive: true,
			},
			{ChannelID: "S1", ExternalID: "odd", Start: at.Add(time.Hour), Stop: at.Add(2 * time.Hour), Title: "Special", Season: new(0), Episode: new(3)},
			{ChannelID: "S1", Start: at.Add(2 * time.Hour), Stop: at.Add(3 * time.Hour), Title: "Later", Episode: new(4)},
		},
	}
	channels := []Channel{{ID: "a", Name: "Local 5"}, {ID: "b", Name: "WABC"}, {ID: "c", Name: "local-5"}, {ID: "blank", Name: " - "}}
	var out strings.Builder
	if err := listing.WriteXMLTV(&out, channels); err != nil {
		t.Fatal(err)
	}
	var doc xmltvDocument
	if err := xml.Unmarshal([]byte(out.String()), &doc); err != nil {
		t.Fatal(err)
	}
	var names [][]string
	for _, ch := range doc.Channels {
		names = append(names, ch.Names)
	}
	if want := [][]string{{"5.1 WABC", "Local 5", "WABC"}, {"Local 5 (S2)"}, {"S3"}}; !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %q", names)
	}
	if doc.Channels[0].Icon == nil || doc.Channels[1].Icon != nil {
		t.Fatalf("icons = %+v", doc.Channels)
	}
	first := doc.Programs[0]
	if first.Start != "20260725200000 +0000" || first.Title != "Tom & Jerry" || first.New == nil || first.Live == nil || !reflect.DeepEqual(first.Categories, []string{"Comedy"}) {
		t.Fatalf("program = %+v", first)
	}
	var numbers [][]xmltvEpisode
	for _, p := range doc.Programs {
		numbers = append(numbers, p.Episodes)
	}
	if want := [][]xmltvEpisode{{{"xmltv_ns", "1.4."}, {"dd_progid", "EP01234567.0012"}}, {{"onscreen", "S00E03"}}, {{"xmltv_ns", ".3."}}}; !reflect.DeepEqual(numbers, want) {
		t.Fatalf("episode numbers = %+v", numbers)
	}
	if doc.Programs[1].New != nil || doc.Programs[1].Live != nil {
		t.Fatalf("a repeat is marked new or live: %+v", doc.Programs[1])
	}
	if err := listing.WriteXMLTV(fullWriter{}, channels); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

type fullWriter struct{}

func (fullWriter) Write([]byte) (int, error) { return 0, errBoom }
