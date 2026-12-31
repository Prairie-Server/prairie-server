package dvr

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/idgen"
)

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
	pairs := map[string]struct{}{}
	var programID, ruleID string
	if _, err := pgx.ForEachRow(rows, []any{&programID, &ruleID}, func() error {
		pairs[PairKey(programID, ruleID)] = struct{}{}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("list scheduled airings: %w", err)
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
