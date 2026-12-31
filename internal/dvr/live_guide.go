package dvr

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// LiveGuide reads the live channels and their guide (tv_channels and
// tv_epg_programs) for the recording rules.
type LiveGuide struct {
	db *pgxpool.Pool
}

func NewLiveGuide(db *pgxpool.Pool) *LiveGuide {
	return &LiveGuide{db: db}
}

// liveProgramSelect reads what live channels really show: not the placeholder
// rows that fill the guide's gaps, nor channels Prairie makes from the
// library, whose programs are files already.
const liveProgramSelect = `SELECT p.id, p.channel_id, p.title, p.start_at, p.end_at, p.is_new,
		COALESCE(p.external_ids ->> 'dd_progid', '')
	FROM tv_epg_programs p
	JOIN tv_channels c ON c.id = p.channel_id
	JOIN tv_sources s ON s.id = c.source_id
	WHERE p.origin = 'xmltv' AND s.kind <> 'scheduled'`

func scanLiveProgram(row scanner) (Program, error) {
	var program Program
	var progID string
	if err := row.Scan(&program.ID, &program.ChannelID, &program.Title, &program.Start, &program.Stop, &program.IsNew, &progID); err != nil {
		return Program{}, err
	}
	program.SeriesID = seriesOf(progID)
	return program, nil
}

// seriesOf is the series of an episode's guide id: EP012345670012 and
// EP01234567.0012 are both of EP01234567. Movies and one-offs have none.
func seriesOf(progID string) string {
	const seriesLen = len("EP01234567")
	progID = strings.ToUpper(strings.TrimSpace(progID))
	if len(progID) < seriesLen || (!strings.HasPrefix(progID, "EP") && !strings.HasPrefix(progID, "SH")) {
		return ""
	}
	return progID[:seriesLen]
}

// Program returns a program on a live channel, or nil when there is none.
func (g *LiveGuide) Program(ctx context.Context, id string) (*Program, error) {
	program, err := scanLiveProgram(g.db.QueryRow(ctx, liveProgramSelect+` AND p.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get program: %w", err)
	}
	return &program, nil
}

// UpcomingPrograms returns the programs on enabled channels that have yet to
// end and start by until.
func (g *LiveGuide) UpcomingPrograms(ctx context.Context, until time.Time) ([]Program, error) {
	rows, err := g.db.Query(ctx, liveProgramSelect+` AND c.enabled AND c.present AND s.enabled
		AND p.end_at > now() AND p.start_at <= $1 ORDER BY p.start_at, p.id`, until)
	if err != nil {
		return nil, fmt.Errorf("list upcoming programs: %w", err)
	}
	programs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Program, error) { return scanLiveProgram(row) })
	if err != nil {
		return nil, fmt.Errorf("list upcoming programs: %w", err)
	}
	return programs, nil
}

// liveChannelSelect takes a channel whose lineup says it cannot be decoded
// for encrypted. A mark with an age came from a failed attempt to play and
// may pass, so it does not count.
const liveChannelSelect = `SELECT c.id, c.unsupported_reason <> '' AND c.unsupported_at IS NULL
	FROM tv_channels c JOIN tv_sources s ON s.id = c.source_id WHERE s.kind <> 'scheduled'`

// Channel returns a live channel. Any other is ErrNotFound, and not nil: a
// recording of a channel nothing can tune would only fail when it is due.
func (g *LiveGuide) Channel(ctx context.Context, id string) (*Channel, error) {
	var channel Channel
	err := g.db.QueryRow(ctx, liveChannelSelect+` AND c.id = $1`, id).Scan(&channel.ID, &channel.Encrypted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get channel: %w", err)
	}
	return &channel, nil
}

func (g *LiveGuide) Channels(ctx context.Context) ([]Channel, error) {
	rows, err := g.db.Query(ctx, liveChannelSelect)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	channels, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Channel, error) {
		var channel Channel
		err := row.Scan(&channel.ID, &channel.Encrypted)
		return channel, err
	})
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	return channels, nil
}

// SourceOf returns the source a channel is tuned from.
func (g *LiveGuide) SourceOf(ctx context.Context, channelID string) (string, error) {
	var sourceID string
	err := g.db.QueryRow(ctx, `SELECT source_id FROM tv_channels WHERE id = $1`, channelID).Scan(&sourceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("find the channel's source: %w", err)
	}
	return sourceID, nil
}
