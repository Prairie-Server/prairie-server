package livetvlegacy

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/prairie-server/prairie-server/internal/guidegen"
	"github.com/prairie-server/prairie-server/internal/livetvlegacy/gracenote"
)

func (s *Service) syncSchedulesDirect(ctx context.Context, source *GuideSource) error {
	if s.sd == nil {
		return ErrNotConfigured
	}
	req := guidegen.SchedulesDirectRequest{
		Username:     strings.TrimSpace(source.Config["username"]),
		PasswordSHA1: strings.TrimSpace(source.Config["password_sha1"]),
		LineupID:     strings.TrimSpace(source.Config["lineup"]),
		Now:          s.now(),
		Days:         configuredDays(source, DefaultSchedulesDirectDays, 21),
	}
	if req.Username == "" || req.PasswordSHA1 == "" || req.LineupID == "" {
		return fmt.Errorf("%w: schedules direct username, password_sha1, and lineup are required", ErrInvalidArgument)
	}
	return s.syncGuide(ctx, source, func(channels []guidegen.Channel, matched func([]guidegen.Match) error) ([]guidegen.Program, error) {
		return guidegen.SchedulesDirect(ctx, s.sd, req, channels, matched)
	})
}

func (s *Service) syncXMLSync(ctx context.Context, source *GuideSource) error {
	if s.gn == nil {
		return ErrNotConfigured
	}
	params := gracenote.GridParams{
		Country:    strings.TrimSpace(source.Config["country"]),
		PostalCode: strings.TrimSpace(source.Config["postalcode"]),
		LineupID:   strings.TrimSpace(source.Config["lineup"]),
		HeadendID:  strings.TrimSpace(source.Config["headend"]),
		Device:     strings.TrimSpace(source.Config["device"]),
	}
	if params.PostalCode == "" || params.LineupID == "" {
		return fmt.Errorf("%w: xml sync postalcode and lineup are required", ErrInvalidArgument)
	}
	if params.Country == "" {
		params.Country = DefaultXMLSyncCountry
	}
	days := configuredDays(source, DefaultXMLSyncDays, MaxXMLSyncDays)
	return s.syncGuide(ctx, source, func(channels []guidegen.Channel, matched func([]guidegen.Match) error) ([]guidegen.Program, error) {
		return guidegen.Gracenote(ctx, s.gn, params, s.now(), days, channels, matched)
	})
}

// configuredDays is the source's "days" setting, or fallback when it is unset
// or outside 1..limit.
func configuredDays(source *GuideSource, fallback, limit int) int {
	n, err := strconv.Atoi(strings.TrimSpace(source.Config["days"]))
	if err != nil || n <= 0 || n > limit {
		return fallback
	}
	return n
}

// syncGuide builds a guide for every channel with fetch, then stores the
// matched stations and the programs.
func (s *Service) syncGuide(ctx context.Context, source *GuideSource, fetch func([]guidegen.Channel, func([]guidegen.Match) error) ([]guidegen.Program, error)) error {
	stored, err := s.store.ListChannels(ctx, "")
	if err != nil {
		return err
	}
	channels := make([]guidegen.Channel, 0, len(stored))
	hasStation := make(map[string]bool, len(stored))
	for _, ch := range stored {
		channels = append(channels, guidegen.Channel{
			ID:        ch.ID,
			Number:    channelDisplayNumber(ch),
			Callsign:  ch.Callsign,
			Name:      ch.Name,
			StationID: ch.GuideStationID,
		})
		hasStation[ch.ID] = strings.TrimSpace(ch.GuideStationID) != ""
	}

	built, err := fetch(channels, func(matches []guidegen.Match) error {
		return s.saveMatches(ctx, matches, hasStation)
	})
	var reqErr *guidegen.RequestError
	if errors.As(err, &reqErr) {
		return fmt.Errorf("%w: %s", ErrInvalidArgument, reqErr.Message)
	}
	if err != nil {
		return err
	}

	programs := make([]Program, 0, len(built))
	for _, p := range built {
		programs = append(programs, Program{
			SourceID:    source.ID,
			ChannelID:   p.ChannelID,
			SeriesID:    p.SeriesID,
			ExternalID:  p.ExternalID,
			Start:       p.Start,
			Stop:        p.Stop,
			Title:       p.Title,
			Subtitle:    p.Subtitle,
			Description: p.Description,
			Season:      p.Season,
			Episode:     p.Episode,
			Genres:      p.Genres,
			ImageURL:    p.ImageURL,
			IsNew:       p.IsNew,
			IsLive:      p.IsLive,
		})
	}
	if err := s.store.UpsertPrograms(ctx, source.ID, programs); err != nil {
		return err
	}
	return s.ApplySeriesRules(ctx)
}

// saveMatches records the station of each newly matched channel, and any
// station logos so the artwork cache can convert them without scanning the
// whole guide.
func (s *Service) saveMatches(ctx context.Context, matches []guidegen.Match, hasStation map[string]bool) error {
	for _, m := range matches {
		if hasStation[m.ChannelID] {
			continue
		}
		if _, err := s.store.UpdateChannel(ctx, m.ChannelID, ChannelPatch{GuideStationID: &m.StationID}); err != nil {
			return err
		}
	}
	for _, m := range matches {
		if m.LogoURL == "" {
			continue
		}
		if _, err := s.store.UpdateChannel(ctx, m.ChannelID, ChannelPatch{LogoURL: &m.LogoURL}); err != nil {
			return err
		}
	}
	return nil
}
