package guidegen

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/schedulesdirect"
)

// Station is one station of a provider's lineup.
type Station struct {
	ID string
	// Number is the first channel number the lineup gives the station.
	Number   string
	Callsign string
	Name     string
	LogoURL  string
}

// Listing is a lineup and its programs, filed by station: channels that show
// the same station share its programs.
type Listing struct {
	Stations []Station
	// Matches are the channels a station was found for.
	Matches []Match
	// Programs carry a station id as their ChannelID. Only the stations that
	// were matched or asked for have any.
	Programs []Program
}

// SchedulesDirectListing downloads a lineup, and the programs of the stations
// that channels match and of the stations in keep. A channel's StationID
// counts only if the lineup has that station.
func SchedulesDirectListing(ctx context.Context, client SchedulesDirectClient, req SchedulesDirectRequest, channels []Channel, keep []string) (Listing, error) {
	token, detail, err := openLineup(ctx, client, req)
	if err != nil {
		return Listing{}, err
	}
	var listing Listing
	if detail == nil {
		return listing, nil
	}
	numbers := map[string]string{}
	for _, m := range detail.Map {
		id := strings.TrimSpace(m.StationID)
		if number := strings.TrimSpace(m.Channel); number != "" && numbers[id] == "" {
			numbers[id] = number
		}
	}
	for _, st := range detail.Stations {
		listing.add(Station{ID: st.StationID, Number: numbers[strings.TrimSpace(st.StationID)], Callsign: st.Callsign, Name: st.Name})
	}
	listing.match(channels, func(ch Channel) string { return resolveGuideStationID(ch, detail) })

	wanted := listing.wanted(keep)
	if len(wanted) == 0 {
		return listing, nil
	}
	listing.Programs, err = schedulesDirectPrograms(ctx, client, token, wanted, sameStation(wanted), req.Now, req.Days)
	return listing, err
}

// GracenoteListing downloads a lineup, and the programs of the stations that
// channels match and of the stations in keep. A channel's StationID counts
// only if the lineup has that station.
func GracenoteListing(ctx context.Context, client GracenoteClient, params gracenote.GridParams, now time.Time, days int, channels []Channel, keep []string) (Listing, error) {
	start := now.UTC().Truncate(time.Hour)
	first, err := client.Grid(ctx, params, start, gracenote.DefaultGridHours)
	if err != nil {
		return Listing{}, err
	}
	var listing Listing
	if first == nil {
		return listing, nil
	}
	for _, st := range first.Channels {
		listing.add(Station{ID: st.ChannelID, Number: st.ChannelNo, Callsign: st.CallSign, LogoURL: gracenote.StationLogoURL(st.Thumbnail)})
	}
	listing.match(channels, func(ch Channel) string { return resolveXMLSyncStationID(ch, first.Channels) })

	wanted := listing.wanted(keep)
	if len(wanted) == 0 {
		return listing, nil
	}
	listing.Programs, err = gracenotePrograms(ctx, client, params, first, sameStation(wanted), start, days)
	return listing, err
}

// add adds a station once: a lineup can list one on several channels.
func (l *Listing) add(st Station) {
	st.ID = strings.TrimSpace(st.ID)
	if st.ID == "" || l.has(st.ID) {
		return
	}
	st.Number, st.Callsign, st.Name, st.LogoURL = strings.TrimSpace(st.Number), strings.TrimSpace(st.Callsign), strings.TrimSpace(st.Name), strings.TrimSpace(st.LogoURL)
	l.Stations = append(l.Stations, st)
}

func (l *Listing) has(stationID string) bool {
	return slices.ContainsFunc(l.Stations, func(st Station) bool { return st.ID == stationID })
}

func (l *Listing) match(channels []Channel, station func(Channel) string) {
	known := make([]Channel, len(channels))
	for i, ch := range channels {
		if ch.StationID = strings.TrimSpace(ch.StationID); !l.has(ch.StationID) {
			ch.StationID = ""
		}
		known[i] = ch
	}
	for _, m := range matchChannels(known, station) {
		if m.StationID = strings.TrimSpace(m.StationID); l.has(m.StationID) {
			l.Matches = append(l.Matches, m)
		}
	}
}

// wanted are the stations to download programs for.
func (l *Listing) wanted(keep []string) []string {
	ids := make([]string, 0, len(l.Matches)+len(keep))
	for _, m := range l.Matches {
		ids = append(ids, m.StationID)
	}
	for _, id := range keep {
		if id = strings.TrimSpace(id); l.has(id) {
			ids = append(ids, id)
		}
	}
	return uniqueStrings(ids)
}

func sameStation(ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		out[id] = id
	}
	return out
}
