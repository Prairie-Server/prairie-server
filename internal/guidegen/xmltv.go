package guidegen

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const xmltvTime = "20060102150405 -0700"

type xmltvDocument struct {
	XMLName  xml.Name       `xml:"tv"`
	Source   string         `xml:"generator-info-name,attr"`
	Channels []xmltvChannel `xml:"channel"`
	Programs []xmltvProgram `xml:"programme"`
}

type xmltvChannel struct {
	ID    string     `xml:"id,attr"`
	Names []string   `xml:"display-name"`
	Icon  *xmltvIcon `xml:"icon"`
}

type xmltvIcon struct {
	Source string `xml:"src,attr"`
}

type xmltvEpisode struct {
	System string `xml:"system,attr"`
	Number string `xml:",chardata"`
}

type xmltvProgram struct {
	Start      string         `xml:"start,attr"`
	Stop       string         `xml:"stop,attr"`
	Channel    string         `xml:"channel,attr"`
	Title      string         `xml:"title"`
	Subtitle   string         `xml:"sub-title,omitempty"`
	Desc       string         `xml:"desc,omitempty"`
	Categories []string       `xml:"category"`
	Icon       *xmltvIcon     `xml:"icon"`
	Episodes   []xmltvEpisode `xml:"episode-num"`
	Live       *struct{}      `xml:"live"`
	New        *struct{}      `xml:"new"`
}

// WriteXMLTV writes the listing as an XMLTV document. A guide importer maps
// channels by name, so each station also carries the exact names of the
// channels matched to it, and no station carries a name matched to another.
func (l Listing) WriteXMLTV(w io.Writer, channels []Channel) error {
	names := make(map[string]string, len(channels))
	for _, ch := range channels {
		names[ch.ID] = ch.Name
	}
	matched := map[string][]string{}
	taken := map[string]bool{}
	for _, m := range l.Matches {
		if name := strings.TrimSpace(names[m.ChannelID]); foldName(name) != "" {
			matched[m.StationID] = append(matched[m.StationID], name)
			taken[foldName(name)] = true
		}
	}

	doc := xmltvDocument{Source: "Prairie"}
	for _, st := range l.Stations {
		doc.Channels = append(doc.Channels, xmltvChannel{ID: st.ID, Names: stationNames(st, matched[st.ID], taken), Icon: icon(st.LogoURL)})
	}
	for _, p := range l.Programs {
		doc.Programs = append(doc.Programs, programElement(p))
	}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	return xml.NewEncoder(w).Encode(doc)
}

// stationNames are the names of a station, the first being the one shown to an
// administrator: "5.1 WABC".
func stationNames(st Station, matched []string, taken map[string]bool) []string {
	label := st.Callsign
	if label == "" {
		label = st.Name
	}
	if label == "" {
		label = st.ID
	}
	own := []string{st.Callsign, st.Name}
	if st.Number != "" {
		label = st.Number + " " + label
	}
	own = append([]string{label}, own...)

	var out []string
	seen := map[string]bool{}
	for _, name := range own {
		if key := foldName(name); key != "" && !seen[key] && !taken[key] {
			seen[key] = true
			out = append(out, name)
		}
	}
	for _, name := range matched {
		if key := foldName(name); !seen[key] {
			seen[key] = true
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		// Every name it has was matched to another station.
		return []string{label + " (" + st.ID + ")"}
	}
	return out
}

// foldName folds a name the way guide matching compares names.
func foldName(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
}

func programElement(p Program) xmltvProgram {
	el := xmltvProgram{
		Start:    p.Start.UTC().Format(xmltvTime),
		Stop:     p.Stop.UTC().Format(xmltvTime),
		Channel:  p.ChannelID,
		Title:    p.Title,
		Subtitle: p.Subtitle,
		Desc:     p.Description,
		Icon:     icon(p.ImageURL),
	}
	for _, genre := range p.Genres {
		if genre = strings.TrimSpace(genre); genre != "" {
			el.Categories = append(el.Categories, genre)
		}
	}
	if number, ok := episodeNumber(p.Season, p.Episode); ok {
		el.Episodes = append(el.Episodes, number)
	}
	if id := progID(p); id != "" {
		el.Episodes = append(el.Episodes, xmltvEpisode{System: "dd_progid", Number: id})
	}
	if p.IsLive {
		el.Live = &struct{}{}
	}
	if p.IsNew {
		el.New = &struct{}{}
	}
	return el
}

func icon(address string) *xmltvIcon {
	if address = strings.TrimSpace(address); address == "" {
		return nil
	}
	return &xmltvIcon{Source: address}
}

// episodeNumber writes the season and episode. xmltv_ns counts from zero and so
// cannot say season 0 (specials), which the onscreen form can.
func episodeNumber(season, episode *int) (xmltvEpisode, bool) {
	if season != nil && *season == 0 && episode != nil && *episode > 0 {
		return xmltvEpisode{System: "onscreen", Number: fmt.Sprintf("S00E%02d", *episode)}, true
	}
	part := func(n *int) string {
		if n == nil || *n < 1 {
			return ""
		}
		return fmt.Sprint(*n - 1)
	}
	s, e := part(season), part(episode)
	if s == "" && e == "" {
		return xmltvEpisode{}, false
	}
	return xmltvEpisode{System: "xmltv_ns", Number: s + "." + e + "."}, true
}

var programIDPattern = regexp.MustCompile(`^([A-Z]{2}\d{8})(\d{4})$`)

// progID is the program's id as XMLTV grabbers write it: "EP01234567.0012".
func progID(p Program) string {
	id := strings.TrimSuffix(p.ExternalID, ":"+p.Start.UTC().Format(time.RFC3339))
	if m := programIDPattern.FindStringSubmatch(id); m != nil {
		return m[1] + "." + m[2]
	}
	return ""
}
