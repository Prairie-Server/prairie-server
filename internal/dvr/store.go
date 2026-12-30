package dvr

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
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
