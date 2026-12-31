package dvr

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/idgen"
)

// PgStore keeps recordings and series rules in PostgreSQL.
type PgStore struct {
	db *pgxpool.Pool
}

func NewPgStore(db *pgxpool.Pool) *PgStore {
	return &PgStore{db: db}
}

const recordingSelectCols = `id, COALESCE(program_id, ''), channel_id, COALESCE(series_rule_id, ''), user_id, COALESCE(profile_id, ''), status, path, COALESCE(library_item_id, ''), start_at, stop_at, title, last_error`

func (s *PgStore) ListRecordings(ctx context.Context, status string) ([]Recording, error) {
	sqlText := `SELECT ` + recordingSelectCols + ` FROM livetv_recordings`
	args := []any{}
	if status != "" {
		sqlText += ` WHERE status = $1`
		args = append(args, status)
	}
	sqlText += ` ORDER BY start_at DESC`
	rows, err := s.db.Query(ctx, sqlText, args...)
	if err != nil {
		return nil, fmt.Errorf("list recordings: %w", err)
	}
	defer rows.Close()
	var recordings []Recording
	for rows.Next() {
		rec, err := scanRecording(rows)
		if err != nil {
			return nil, err
		}
		recordings = append(recordings, rec)
	}
	return recordings, rows.Err()
}

func (s *PgStore) GetRecording(ctx context.Context, id string) (*Recording, error) {
	rec, err := scanRecording(s.db.QueryRow(ctx, `SELECT `+recordingSelectCols+` FROM livetv_recordings WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get recording: %w", err)
	}
	return &rec, nil
}

func (s *PgStore) CreateRecording(ctx context.Context, rec *Recording) (*Recording, error) {
	if rec.ID == "" {
		id, err := idgen.NextID()
		if err != nil {
			return nil, err
		}
		rec.ID = id
	}
	if rec.Status == "" {
		rec.Status = "scheduled"
	}
	out, err := scanRecording(s.db.QueryRow(ctx, `
		INSERT INTO livetv_recordings (id, program_id, channel_id, series_rule_id, user_id, profile_id, status, path, library_item_id, start_at, stop_at, title, last_error)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING `+recordingSelectCols,
		rec.ID, nullString(rec.ProgramID), rec.ChannelID, nullString(rec.SeriesRuleID), nullInt(rec.UserID), rec.ProfileID, rec.Status, rec.Path, nullString(rec.LibraryItemID), rec.Start, rec.Stop, rec.Title, rec.LastError))
	if err != nil {
		return nil, fmt.Errorf("create recording: %w", err)
	}
	return &out, nil
}

func (s *PgStore) UpdateRecording(ctx context.Context, rec *Recording) (*Recording, error) {
	if rec == nil || rec.ID == "" {
		return nil, fmt.Errorf("update recording: id required")
	}
	out, err := scanRecording(s.db.QueryRow(ctx, `
		UPDATE livetv_recordings
		SET status = $2,
			path = $3,
			library_item_id = $4,
			last_error = $5,
			start_at = $6,
			stop_at = $7,
			title = $8,
			updated_at = now()
		WHERE id = $1
		RETURNING `+recordingSelectCols,
		rec.ID, rec.Status, rec.Path, nullString(rec.LibraryItemID), rec.LastError, rec.Start, rec.Stop, rec.Title))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("update recording: %w", err)
	}
	return &out, nil
}

func (s *PgStore) CancelRecording(ctx context.Context, id string) (*Recording, error) {
	rec, err := scanRecording(s.db.QueryRow(ctx, `
		UPDATE livetv_recordings SET status = 'cancelled', updated_at = now()
		WHERE id = $1
		RETURNING `+recordingSelectCols, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cancel recording: %w", err)
	}
	return &rec, nil
}

func (s *PgStore) RecordingExists(ctx context.Context, programID, seriesRuleID string) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM livetv_recordings WHERE program_id IS NOT DISTINCT FROM $1 AND series_rule_id IS NOT DISTINCT FROM $2 AND status <> 'cancelled')`, nullString(programID), nullString(seriesRuleID)).Scan(&exists)
	return exists, err
}

// ListActiveRecordingPairs returns the program and rule pairs a series rule must
// not schedule again. A recording that failed because its channel was encrypted
// is left out, so the rule can pick the airing up if the channel opens.
func (s *PgStore) ListActiveRecordingPairs(ctx context.Context) (map[string]struct{}, error) {
	rows, err := s.db.Query(ctx, `
		SELECT COALESCE(program_id, ''), COALESCE(series_rule_id, '')
		FROM livetv_recordings
		WHERE status <> 'cancelled' AND NOT (status = 'failed' AND last_error = $1)`, ErrChannelEncrypted.Error())
	if err != nil {
		return nil, fmt.Errorf("list active recording pairs: %w", err)
	}
	defer rows.Close()
	out := map[string]struct{}{}
	for rows.Next() {
		var programID, seriesRuleID string
		if err := rows.Scan(&programID, &seriesRuleID); err != nil {
			return nil, err
		}
		out[PairKey(programID, seriesRuleID)] = struct{}{}
	}
	return out, rows.Err()
}

func (s *PgStore) FailDueRecordings(ctx context.Context, now time.Time, message string) (int, error) {
	tag, err := s.db.Exec(ctx, `
		UPDATE livetv_recordings
		SET status = 'failed', last_error = $2, updated_at = now()
		WHERE status = 'scheduled' AND start_at <= $1`, now, message)
	if err != nil {
		return 0, fmt.Errorf("fail due recordings: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

const seriesRuleSelectCols = `id, series_id, channel_id, user_id, COALESCE(profile_id, ''), title_match, new_only, keep_last, enabled`

func (s *PgStore) ListSeriesRules(ctx context.Context) ([]SeriesRule, error) {
	rows, err := s.db.Query(ctx, `SELECT `+seriesRuleSelectCols+` FROM livetv_series_rules ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("list series rules: %w", err)
	}
	defer rows.Close()
	var rules []SeriesRule
	for rows.Next() {
		rule, err := scanSeriesRule(rows)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

func (s *PgStore) GetSeriesRule(ctx context.Context, id string) (*SeriesRule, error) {
	rule, err := scanSeriesRule(s.db.QueryRow(ctx, `SELECT `+seriesRuleSelectCols+` FROM livetv_series_rules WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get series rule: %w", err)
	}
	return &rule, nil
}

func (s *PgStore) CreateSeriesRule(ctx context.Context, rule *SeriesRule) (*SeriesRule, error) {
	if rule.ID == "" {
		id, err := idgen.NextID()
		if err != nil {
			return nil, err
		}
		rule.ID = id
	}
	out, err := scanSeriesRule(s.db.QueryRow(ctx, `
		INSERT INTO livetv_series_rules (id, series_id, channel_id, user_id, profile_id, title_match, new_only, keep_last, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING `+seriesRuleSelectCols,
		rule.ID, rule.SeriesID, rule.ChannelID, nullInt(rule.UserID), rule.ProfileID, rule.TitleMatch, rule.NewOnly, rule.KeepLast, rule.Enabled))
	if err != nil {
		return nil, fmt.Errorf("create series rule: %w", err)
	}
	return &out, nil
}

func (s *PgStore) DeleteSeriesRule(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM livetv_series_rules WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete series rule: %w", err)
	}
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRecording(row scanner) (Recording, error) {
	var rec Recording
	var userID sql.NullInt64
	if err := row.Scan(&rec.ID, &rec.ProgramID, &rec.ChannelID, &rec.SeriesRuleID, &userID, &rec.ProfileID, &rec.Status, &rec.Path, &rec.LibraryItemID,
		&rec.Start, &rec.Stop, &rec.Title, &rec.LastError); err != nil {
		return Recording{}, err
	}
	if userID.Valid {
		rec.UserID = int(userID.Int64)
	}
	return rec, nil
}

func scanSeriesRule(row scanner) (SeriesRule, error) {
	var rule SeriesRule
	var channelID sql.NullString
	var userID sql.NullInt64
	if err := row.Scan(&rule.ID, &rule.SeriesID, &channelID, &userID, &rule.ProfileID, &rule.TitleMatch, &rule.NewOnly, &rule.KeepLast, &rule.Enabled); err != nil {
		return SeriesRule{}, err
	}
	rule.ChannelID = nullStringPtr(channelID)
	if userID.Valid {
		rule.UserID = int(userID.Int64)
	}
	return rule, nil
}

func nullStringPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	return &v.String
}

func nullString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func nullInt(v int) any {
	if v == 0 {
		return nil
	}
	return v
}

// uniqueViolation is PostgreSQL's code for a row a unique index refuses.
const uniqueViolation = "23505"

// LiveStore keeps the recordings of live channels (tv_channels) and their
// series rules in PostgreSQL. PgStore keeps those of the earlier Live TV.
type LiveStore struct {
	db *pgxpool.Pool
}

func NewLiveStore(db *pgxpool.Pool) *LiveStore {
	return &LiveStore{db: db}
}

func (s *LiveStore) ListRecordings(ctx context.Context, status string) ([]Recording, error) {
	rows, err := s.db.Query(ctx, `SELECT `+recordingSelectCols+` FROM dvr_recordings
		WHERE $1::text = '' OR status = $1::text ORDER BY start_at DESC, id`, status)
	if err != nil {
		return nil, fmt.Errorf("list recordings: %w", err)
	}
	recordings, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Recording, error) { return scanRecording(row) })
	if err != nil {
		return nil, fmt.Errorf("list recordings: %w", err)
	}
	return recordings, nil
}

func (s *LiveStore) GetRecording(ctx context.Context, id string) (*Recording, error) {
	return oneRecording(s.db.QueryRow(ctx, `SELECT `+recordingSelectCols+` FROM dvr_recordings WHERE id = $1`, id))
}

// CreateRecording stores a recording with a copy of what the guide and the
// lineup say of it now. ErrAlreadyScheduled when its rule has the airing.
func (s *LiveStore) CreateRecording(ctx context.Context, rec *Recording) (*Recording, error) {
	id, err := idgen.NextID()
	if err != nil {
		return nil, err
	}
	created, err := oneRecording(s.db.QueryRow(ctx, `INSERT INTO dvr_recordings
			(id, program_id, channel_id, series_rule_id, user_id, profile_id, status, path, library_item_id,
			 start_at, stop_at, title, last_error,
			 subtitle, description, season_number, episode_number, channel_number, channel_name)
		SELECT $1::text, $2::text, $3::text, $4::text, $5::integer, $6::text, $7::text, $8::text, $9::text,
			$10::timestamptz, $11::timestamptz, $12::text, $13::text,
			COALESCE(p.subtitle, ''), COALESCE(p.description, ''), p.season_number, p.episode_number,
			COALESCE(c.number, ''), COALESCE(c.name, '')
		FROM (SELECT 1) one
		LEFT JOIN tv_channels c ON c.id = $3::text
		LEFT JOIN tv_epg_programs p ON p.id = $2::text
		RETURNING `+recordingSelectCols,
		id, nullString(rec.ProgramID), rec.ChannelID, nullString(rec.SeriesRuleID), nullInt(rec.UserID), rec.ProfileID,
		rec.Status, rec.Path, nullString(rec.LibraryItemID), rec.Start, rec.Stop, rec.Title, rec.LastError))
	var refused *pgconn.PgError
	if errors.As(err, &refused) && refused.Code == uniqueViolation {
		return nil, ErrAlreadyScheduled
	}
	if err != nil {
		return nil, fmt.Errorf("create recording: %w", err)
	}
	return created, nil
}

// UpdateRecording stores what the recorder did. A cancelled recording stays
// cancelled: the recorder may be starting it at that moment, and lets go of
// it on its next pass.
func (s *LiveStore) UpdateRecording(ctx context.Context, rec *Recording) (*Recording, error) {
	updated, err := oneRecording(s.db.QueryRow(ctx, `UPDATE dvr_recordings SET
			status = CASE WHEN status = 'cancelled' THEN status ELSE $2 END,
			path = $3, library_item_id = $4, last_error = $5, start_at = $6, stop_at = $7, title = $8, updated_at = now()
		WHERE id = $1 RETURNING `+recordingSelectCols,
		rec.ID, rec.Status, rec.Path, nullString(rec.LibraryItemID), rec.LastError, rec.Start, rec.Stop, rec.Title))
	if err != nil {
		return nil, fmt.Errorf("update recording: %w", err)
	}
	if updated == nil {
		return nil, ErrNotFound
	}
	return updated, nil
}

// CancelRecording cancels a recording that is not over yet; one that is over
// is returned as it is.
func (s *LiveStore) CancelRecording(ctx context.Context, id string) (*Recording, error) {
	rec, err := oneRecording(s.db.QueryRow(ctx, `UPDATE dvr_recordings SET
			status = CASE WHEN status IN ('scheduled', 'recording') THEN 'cancelled' ELSE status END, updated_at = now()
		WHERE id = $1 RETURNING `+recordingSelectCols, id))
	if err != nil {
		return nil, fmt.Errorf("cancel recording: %w", err)
	}
	if rec == nil {
		return nil, ErrNotFound
	}
	return rec, nil
}

func (s *LiveStore) RecordingExists(ctx context.Context, programID, seriesRuleID string) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM dvr_recordings
		WHERE program_id = $1 AND COALESCE(series_rule_id, '') = $2 AND status <> 'cancelled')`, programID, seriesRuleID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("find recording: %w", err)
	}
	return exists, nil
}

// ListActiveRecordingPairs returns the airings each rule is done with. A
// cancelled one is among them, or the rule would schedule it again. One that
// failed because its channel was encrypted is not: the channel may open.
func (s *LiveStore) ListActiveRecordingPairs(ctx context.Context) (map[string]struct{}, error) {
	rows, err := s.db.Query(ctx, `SELECT program_id, series_rule_id FROM dvr_recordings
		WHERE program_id IS NOT NULL AND series_rule_id IS NOT NULL AND NOT (status = 'failed' AND last_error = $1)`,
		ErrChannelEncrypted.Error())
	if err != nil {
		return nil, fmt.Errorf("list scheduled airings: %w", err)
	}
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var programID, ruleID string
		err := row.Scan(&programID, &ruleID)
		return PairKey(programID, ruleID), err
	})
	if err != nil {
		return nil, fmt.Errorf("list scheduled airings: %w", err)
	}
	pairs := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		pairs[key] = struct{}{}
	}
	return pairs, nil
}

func (s *LiveStore) FailDueRecordings(ctx context.Context, now time.Time, message string) (int, error) {
	tag, err := s.db.Exec(ctx, `UPDATE dvr_recordings SET status = 'failed', last_error = $2, updated_at = now()
		WHERE status = 'scheduled' AND start_at <= $1`, now, message)
	if err != nil {
		return 0, fmt.Errorf("fail due recordings: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

func (s *LiveStore) ListSeriesRules(ctx context.Context) ([]SeriesRule, error) {
	rows, err := s.db.Query(ctx, `SELECT `+seriesRuleSelectCols+` FROM dvr_series_rules ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list series rules: %w", err)
	}
	rules, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SeriesRule, error) { return scanSeriesRule(row) })
	if err != nil {
		return nil, fmt.Errorf("list series rules: %w", err)
	}
	return rules, nil
}

func (s *LiveStore) GetSeriesRule(ctx context.Context, id string) (*SeriesRule, error) {
	rule, err := scanSeriesRule(s.db.QueryRow(ctx, `SELECT `+seriesRuleSelectCols+` FROM dvr_series_rules WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get series rule: %w", err)
	}
	return &rule, nil
}

func (s *LiveStore) CreateSeriesRule(ctx context.Context, rule *SeriesRule) (*SeriesRule, error) {
	id, err := idgen.NextID()
	if err != nil {
		return nil, err
	}
	created, err := scanSeriesRule(s.db.QueryRow(ctx, `INSERT INTO dvr_series_rules
			(id, series_id, channel_id, user_id, profile_id, title_match, new_only, keep_last, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING `+seriesRuleSelectCols,
		id, rule.SeriesID, rule.ChannelID, nullInt(rule.UserID), rule.ProfileID, rule.TitleMatch, rule.NewOnly, rule.KeepLast, rule.Enabled))
	if err != nil {
		return nil, fmt.Errorf("create series rule: %w", err)
	}
	return &created, nil
}

func (s *LiveStore) DeleteSeriesRule(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM dvr_series_rules WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete series rule: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// oneRecording is the recording of a row, or nil when there is none.
func oneRecording(row pgx.Row) (*Recording, error) {
	rec, err := scanRecording(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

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
