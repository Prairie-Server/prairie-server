package guidegen

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
)

// gridPause is the wait between downloads, to go easy on the provider.
const gridPause = 100 * time.Millisecond

// GracenoteClient is the part of the Gracenote grid API a guide needs.
type GracenoteClient interface {
	Grid(ctx context.Context, params gracenote.GridParams, start time.Time, hours int) (*gracenote.GridResponse, error)
	AssetURL(assetID string) string
}

// Gracenote downloads the guide for channels, starting at the hour of now. It
// calls matched with the stations it chose, and their logos, after the first
// download and before the rest.
func Gracenote(ctx context.Context, client GracenoteClient, params gracenote.GridParams, now time.Time, days int, channels []Channel, matched func([]Match) error) ([]Program, error) {
	start := now.UTC().Truncate(time.Hour)
	first, err := client.Grid(ctx, params, start, gracenote.DefaultGridHours)
	if err != nil {
		return nil, err
	}
	matches := matchChannels(channels, func(ch Channel) string { return resolveXMLSyncStationID(ch, first.Channels) })
	if len(matches) == 0 {
		return nil, &RequestError{"no channels mapped to XML sync stations; set guide station IDs or match channel numbers/callsigns"}
	}
	logos := map[string]string{}
	for _, st := range first.Channels {
		logos[strings.TrimSpace(st.ChannelID)] = gracenote.StationLogoURL(st.Thumbnail)
	}
	for i := range matches {
		matches[i].LogoURL = strings.TrimSpace(logos[matches[i].StationID])
	}
	if err := matched(matches); err != nil {
		return nil, err
	}

	return gracenotePrograms(ctx, client, params, first, channelsByStation(matches), start, days)
}

// gracenotePrograms files the programs of the first grid, and of the grids
// after it, under the channel channelByStation names for each station.
func gracenotePrograms(ctx context.Context, client GracenoteClient, params gracenote.GridParams, first *gracenote.GridResponse, channelByStation map[string]string, start time.Time, days int) ([]Program, error) {
	programs := make([]Program, 0)
	appendGrid := func(grid *gracenote.GridResponse) {
		if grid == nil {
			return
		}
		for _, st := range grid.Channels {
			channelID := channelByStation[strings.TrimSpace(st.ChannelID)]
			if channelID == "" {
				continue
			}
			for _, ev := range st.Events {
				if prog := gracenoteProgram(channelID, ev, client.AssetURL); prog != nil {
					programs = append(programs, *prog)
				}
			}
		}
	}
	appendGrid(first)

	windows := days * (24 / gracenote.DefaultGridHours)
	for i := 1; i < windows; i++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(gridPause):
		}
		windowStart := start.Add(time.Duration(i*gracenote.DefaultGridHours) * time.Hour)
		grid, err := client.Grid(ctx, params, windowStart, gracenote.DefaultGridHours)
		if err != nil {
			return nil, err
		}
		appendGrid(grid)
	}
	return programs, nil
}

func gracenoteProgram(channelID string, ev gracenote.Event, assetURL func(string) string) *Program {
	start, err := time.Parse(time.RFC3339, strings.TrimSpace(ev.StartTime))
	if err != nil {
		return nil
	}
	stop, err := time.Parse(time.RFC3339, strings.TrimSpace(ev.EndTime))
	if err != nil {
		if mins, convErr := strconv.Atoi(strings.TrimSpace(ev.Duration)); convErr == nil && mins > 0 {
			stop = start.Add(time.Duration(mins) * time.Minute)
		} else {
			return nil
		}
	}
	if !stop.After(start) {
		return nil
	}
	title := strings.TrimSpace(ev.Program.Title)
	if title == "" {
		title = strings.TrimSpace(ev.Program.ID)
	}
	if title == "" {
		return nil
	}
	externalID := strings.TrimSpace(ev.Program.ID)
	if externalID == "" {
		externalID = title
	}
	externalID += ":" + start.UTC().Format(time.RFC3339)

	series := strings.TrimSpace(ev.Program.SeriesID)
	if series == "" {
		series = seriesID(ev.Program.ID, title)
	} else {
		series = strings.ToLower(series)
	}

	genres := make([]string, 0, len(ev.Filter))
	for _, g := range ev.Filter {
		g = strings.TrimSpace(strings.TrimPrefix(g, "filter-"))
		if g == "" {
			continue
		}
		genres = append(genres, g)
	}
	isNew := false
	isLive := false
	for _, flag := range ev.Flag {
		switch strings.ToLower(strings.TrimSpace(flag)) {
		case "new":
			isNew = true
		case "live":
			isLive = true
		}
	}

	imageURL := ""
	if assetURL != nil {
		imageURL = assetURL(ev.Thumbnail)
	}

	return &Program{
		ChannelID:   channelID,
		SeriesID:    series,
		ExternalID:  externalID,
		Start:       start.UTC(),
		Stop:        stop.UTC(),
		Title:       title,
		Subtitle:    strings.TrimSpace(ev.Program.EpisodeTitle),
		Description: strings.TrimSpace(ev.Program.ShortDesc),
		Season:      ev.Program.Season,
		Episode:     ev.Program.Episode,
		Genres:      genres,
		ImageURL:    imageURL,
		IsNew:       isNew,
		IsLive:      isLive,
	}
}
