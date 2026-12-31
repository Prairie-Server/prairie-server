// Package guidegen builds a program guide for a set of channels from Schedules
// Direct or Gracenote. It works out which provider station each channel is,
// downloads the listings and returns programs. It stores nothing, so any Live
// TV system can use it.
package guidegen

import (
	"strings"
	"time"
)

// Channel is what guidegen needs to know to match a channel to a station.
type Channel struct {
	ID string
	// Number is the number viewers see, such as "5.1".
	Number   string
	Callsign string
	Name     string
	// StationID is the provider station already chosen for the channel. When it
	// is set it always wins over matching.
	StationID string
	// NameOnly is a channel whose number is not one a broadcaster gave it, such
	// as a playlist's. It is matched by its exact callsign or name alone.
	NameOnly bool
}

// Match says which provider station a channel is.
type Match struct {
	ChannelID string
	StationID string
	// LogoURL is the station's logo, when the provider sends one.
	LogoURL string
}

// Program is one airing on a channel.
type Program struct {
	ChannelID   string
	SeriesID    string
	ExternalID  string
	Start       time.Time
	Stop        time.Time
	Title       string
	Subtitle    string
	Description string
	Season      *int
	Episode     *int
	Genres      []string
	ImageURL    string
	IsNew       bool
	IsLive      bool
}

// RequestError is a problem the admin can fix, such as a wrong lineup or
// password. Its message is meant to be shown.
type RequestError struct{ Message string }

func (e *RequestError) Error() string { return e.Message }

// channelsByStation returns the channel that gets each station's programs. When
// channels share a station, the last one gets them.
func channelsByStation(matches []Match) map[string]string {
	out := make(map[string]string, len(matches))
	for _, m := range matches {
		out[m.StationID] = m.ChannelID
	}
	return out
}

func matchChannels(channels []Channel, station func(Channel) string) []Match {
	matches := make([]Match, 0, len(channels))
	for _, ch := range channels {
		if id := station(ch); id != "" {
			matches = append(matches, Match{ChannelID: ch.ID, StationID: id})
		}
	}
	return matches
}

// wantedNumber is the channel number to look for in a lineup, or "" when the
// channel's number says nothing about one.
func wantedNumber(ch Channel) string {
	if ch.NameOnly || strings.TrimSpace(ch.Number) == "" {
		return ""
	}
	return normalizeChannelNumber(ch.Number)
}

func normalizeChannelNumber(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	raw = strings.TrimLeft(raw, "0")
	if raw == "" {
		return "0"
	}
	return raw
}

func seriesID(programID, title string) string {
	programID = strings.TrimSpace(programID)
	if len(programID) >= 10 && (strings.HasPrefix(programID, "EP") || strings.HasPrefix(programID, "SH") || strings.HasPrefix(programID, "MV")) {
		return strings.ToLower(programID[:10])
	}
	return SeriesIDFromTitle(title)
}

// SeriesIDFromTitle makes a series ID for a program whose provider gives none.
func SeriesIDFromTitle(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(title), "-"))
}
