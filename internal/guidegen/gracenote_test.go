package guidegen

import (
	"strings"
	"testing"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
)

func TestXMLSyncStationMatch(t *testing.T) {
	stations := []gracenote.Channel{
		{ChannelID: "20371", CallSign: "KDTNDT", ChannelNo: "2.1"},
		{ChannelID: "20454", CallSign: "KINGDT", ChannelNo: "5.1"},
		{ChannelID: "", CallSign: "SKIP", ChannelNo: "9.1"}, // empty id skipped
		{ChannelID: "30001", CallSign: "WFAA", ChannelNo: "8.1"},
		{ChannelID: "30002", CallSign: "WFAA", ChannelNo: "8.2"},
		{ChannelID: "40001", CallSign: "KXAS", ChannelNo: "5.2"},
		{ChannelID: "50001", CallSign: "KABC", ChannelNo: "7.1"},
		{ChannelID: "50002", CallSign: "KXYZ", ChannelNo: "7.3"},
	}
	got := resolveXMLSyncStationID(Channel{Number: "2.1", Callsign: "KDTN-DT"}, stations)
	if got != "20371" {
		t.Fatalf("number match = %q", got)
	}
	got = resolveXMLSyncStationID(Channel{Number: "9.1", Callsign: "KING-DT"}, stations)
	if got != "20454" {
		t.Fatalf("callsign match = %q", got)
	}
	got = resolveXMLSyncStationID(Channel{Number: "2.1", StationID: "manual"}, stations)
	if got != "manual" {
		t.Fatalf("override = %q", got)
	}
	// Name fallback when callsign empty.
	got = resolveXMLSyncStationID(Channel{Number: "99.1", Name: "KING-DT"}, stations)
	if got != "20454" {
		t.Fatalf("name fallback = %q", got)
	}
	// Duplicate callsign disambiguated by major → unique filtered id.
	got = resolveXMLSyncStationID(Channel{Number: "8.9", Callsign: "WFAA"}, stations)
	if got != "30001" {
		t.Fatalf("major-disambiguated callsign = %q want 30001 (.1)", got)
	}
	// Single station on major with no callsign → major-only match.
	got = resolveXMLSyncStationID(Channel{Number: "5.9", Callsign: "UNKNOWN"}, []gracenote.Channel{
		{ChannelID: "solo", CallSign: "OTHER", ChannelNo: "5.3"},
	})
	if got != "solo" {
		t.Fatalf("major-only = %q", got)
	}
	// Prefer .1 among same major when callsign misses.
	got = resolveXMLSyncStationID(Channel{Number: "7.9", Callsign: "ZZZZ"}, stations)
	if got != "50001" {
		t.Fatalf(".1 preference = %q", got)
	}
	// No match.
	got = resolveXMLSyncStationID(Channel{Number: "99.9", Callsign: "ZZZZ"}, stations)
	if got != "" {
		t.Fatalf("no match = %q", got)
	}
	// Empty callsign/name skips callsign branch entirely.
	got = resolveXMLSyncStationID(Channel{Number: "99.1"}, stations)
	if got != "" {
		t.Fatalf("empty identity = %q", got)
	}
	// Multiple callsign hits on different majors → unique after major filter.
	got = resolveXMLSyncStationID(Channel{Number: "7.9", Callsign: "WFAA"}, []gracenote.Channel{
		{ChannelID: "a", CallSign: "WFAA", ChannelNo: "7.1"},
		{ChannelID: "b", CallSign: "WFAA", ChannelNo: "8.1"},
	})
	if got != "a" {
		t.Fatalf("cross-major filter = %q", got)
	}
}

func TestProgramFromGracenoteEventBranches(t *testing.T) {
	if gracenoteProgram("c", gracenote.Event{StartTime: "bad"}, nil) != nil {
		t.Fatal("bad start")
	}
	// EndTime missing → duration fallback.
	ev := gracenote.Event{
		StartTime: "2026-07-27T08:00:00Z",
		Duration:  "45",
		Program:   gracenote.Program{Title: "News"},
		Filter:    []string{"filter-", "filter-Sports", ""},
		Flag:      []string{"Live", "other"},
	}
	p := gracenoteProgram("c", ev, nil)
	if p == nil || !p.Stop.Equal(p.Start.Add(45*time.Minute)) || !p.IsLive {
		t.Fatalf("duration/live = %+v", p)
	}
	if len(p.Genres) != 1 || p.Genres[0] != "Sports" {
		t.Fatalf("genres = %+v", p.Genres)
	}
	// Bad end + bad duration → nil.
	if gracenoteProgram("c", gracenote.Event{
		StartTime: "2026-07-27T08:00:00Z", EndTime: "nope", Duration: "x",
		Program: gracenote.Program{Title: "T"},
	}, nil) != nil {
		t.Fatal("expected nil for unusable end")
	}
	// stop <= start → nil.
	if gracenoteProgram("c", gracenote.Event{
		StartTime: "2026-07-27T08:00:00Z", EndTime: "2026-07-27T08:00:00Z",
		Program: gracenote.Program{Title: "T"},
	}, nil) != nil {
		t.Fatal("expected nil for non-positive window")
	}
	// Title falls back to program id; empty both → nil.
	p = gracenoteProgram("c", gracenote.Event{
		StartTime: "2026-07-27T08:00:00Z", EndTime: "2026-07-27T09:00:00Z",
		Program: gracenote.Program{ID: "SH1"},
	}, nil)
	if p == nil || p.Title != "SH1" {
		t.Fatalf("title from id = %+v", p)
	}
	if gracenoteProgram("c", gracenote.Event{
		StartTime: "2026-07-27T08:00:00Z", EndTime: "2026-07-27T09:00:00Z",
	}, nil) != nil {
		t.Fatal("expected nil without title/id")
	}
	// Empty external id uses title; series id derived; asset URL applied.
	p = gracenoteProgram("c", gracenote.Event{
		StartTime: "2026-07-27T08:00:00Z", EndTime: "2026-07-27T09:00:00Z",
		Thumbnail: "thumb",
		Program:   gracenote.Program{Title: "Solo"},
	}, func(th string) string { return "https://img/" + th })
	if p == nil || p.ImageURL != "https://img/thumb" || p.SeriesID == "" || !strings.Contains(p.ExternalID, "Solo:") {
		t.Fatalf("derived fields = %+v", p)
	}
	// Explicit series id is lowercased.
	p = gracenoteProgram("c", gracenote.Event{
		StartTime: "2026-07-27T08:00:00Z", EndTime: "2026-07-27T09:00:00Z",
		Program: gracenote.Program{Title: "T", SeriesID: "SHABC", ID: "ep1"},
	}, nil)
	if p == nil || p.SeriesID != "shabc" {
		t.Fatalf("series id = %+v", p)
	}
}
