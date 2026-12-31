package guidegen

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/prairie-server/prairie-server/internal/livetvlegacy/schedulesdirect"
)

// SchedulesDirectClient is the part of the Schedules Direct API a guide needs.
type SchedulesDirectClient interface {
	Token(ctx context.Context, username, passwordSHA1 string) (string, error)
	AddLineup(ctx context.Context, token, lineupID string) error
	Lineup(ctx context.Context, token, lineupID string) (*schedulesdirect.LineupDetail, error)
	Schedules(ctx context.Context, token string, reqs []schedulesdirect.ScheduleRequest) ([]schedulesdirect.StationSchedule, error)
	Programs(ctx context.Context, token string, programIDs []string) ([]schedulesdirect.ProgramDetail, error)
}

// SchedulesDirectRequest says which listings to download.
type SchedulesDirectRequest struct {
	Username     string
	PasswordSHA1 string
	LineupID     string
	Now          time.Time
	Days         int
}

// SchedulesDirect downloads the guide for channels. It calls matched with the
// stations it chose before it downloads any listings.
func SchedulesDirect(ctx context.Context, client SchedulesDirectClient, req SchedulesDirectRequest, channels []Channel, matched func([]Match) error) ([]Program, error) {
	token, detail, err := openLineup(ctx, client, req)
	if err != nil {
		return nil, err
	}

	matches := matchChannels(channels, func(ch Channel) string { return resolveGuideStationID(ch, detail) })
	if len(matches) == 0 {
		return nil, &RequestError{"no channels mapped to Schedules Direct stations; set guide station IDs or match channel numbers/callsigns"}
	}
	if err := matched(matches); err != nil {
		return nil, err
	}

	stationIDs := make([]string, 0, len(matches))
	for _, m := range matches {
		stationIDs = append(stationIDs, m.StationID)
	}
	return schedulesDirectPrograms(ctx, client, token, uniqueStrings(stationIDs), channelsByStation(matches), req.Now, req.Days)
}

// openLineup signs in and reads the lineup.
func openLineup(ctx context.Context, client SchedulesDirectClient, req SchedulesDirectRequest) (string, *schedulesdirect.LineupDetail, error) {
	token, err := client.Token(ctx, req.Username, req.PasswordSHA1)
	if err != nil {
		return "", nil, requestError(err)
	}
	if err := client.AddLineup(ctx, token, req.LineupID); err != nil {
		return "", nil, requestError(err)
	}
	detail, err := client.Lineup(ctx, token, req.LineupID)
	if err != nil {
		return "", nil, requestError(err)
	}
	return token, detail, nil
}

// schedulesDirectPrograms downloads the listings of stationIDs and files each
// program under the channel channelByStation names for its station.
func schedulesDirectPrograms(ctx context.Context, client SchedulesDirectClient, token string, stationIDs []string, channelByStation map[string]string, now time.Time, days int) ([]Program, error) {
	dates := scheduleDates(now, days)
	reqs := make([]schedulesdirect.ScheduleRequest, 0, len(stationIDs))
	for _, stationID := range stationIDs {
		reqs = append(reqs, schedulesdirect.ScheduleRequest{StationID: stationID, Date: dates})
	}
	schedules, err := client.Schedules(ctx, token, reqs)
	if err != nil {
		return nil, requestError(err)
	}

	programIDs := make([]string, 0)
	seenProgram := map[string]bool{}
	for _, sched := range schedules {
		if sched.Code != 0 {
			continue
		}
		for _, p := range sched.Programs {
			id := strings.TrimSpace(p.ProgramID)
			if id == "" || seenProgram[id] {
				continue
			}
			seenProgram[id] = true
			programIDs = append(programIDs, id)
		}
	}
	byProgramID := map[string]schedulesdirect.ProgramDetail{}
	if len(programIDs) > 0 {
		programDetails, err := client.Programs(ctx, token, programIDs)
		if err != nil {
			return nil, requestError(err)
		}
		for _, p := range programDetails {
			byProgramID[p.ProgramID] = p
		}
	}

	programs := make([]Program, 0)
	for _, sched := range schedules {
		if sched.Code != 0 {
			continue
		}
		channelID := channelByStation[sched.StationID]
		if channelID == "" {
			continue
		}
		for _, airing := range sched.Programs {
			start, err := time.Parse(time.RFC3339, airing.AirDateTime)
			if err != nil {
				continue
			}
			if airing.Duration <= 0 {
				continue
			}
			stop := start.Add(time.Duration(airing.Duration) * time.Second)
			detail := byProgramID[airing.ProgramID]
			title := detail.Title()
			if title == "" {
				title = airing.ProgramID
			}
			season, episode := detail.SeasonEpisode()
			isNew := airing.New != nil && *airing.New
			isLive := airing.Live != nil && *airing.Live
			programs = append(programs, Program{
				ChannelID:   channelID,
				SeriesID:    seriesID(airing.ProgramID, title),
				ExternalID:  airing.ProgramID + ":" + start.UTC().Format(time.RFC3339),
				Start:       start.UTC(),
				Stop:        stop.UTC(),
				Title:       title,
				Subtitle:    strings.TrimSpace(detail.EpisodeTitle150),
				Description: detail.Description(),
				Season:      season,
				Episode:     episode,
				Genres:      append([]string{}, detail.Genres...),
				IsNew:       isNew,
				IsLive:      isLive,
			})
		}
	}
	return programs, nil
}

// requestError marks an error the Schedules Direct API reported (sign-in,
// lineup, quota) as one the admin can fix. Other errors pass through.
func requestError(err error) error {
	var apiErr schedulesdirect.APIError
	if errors.As(err, &apiErr) {
		return &RequestError{apiErr.Error()}
	}
	return err
}

func scheduleDates(now time.Time, days int) []string {
	out := make([]string, 0, days)
	day := now.UTC()
	for i := 0; i < days; i++ {
		out = append(out, day.AddDate(0, 0, i).Format("2006-01-02"))
	}
	return out
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}
