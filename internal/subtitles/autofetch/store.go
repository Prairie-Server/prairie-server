package autofetch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// missingSQL yields (media_file_id, language, created_at) for every wanted
// language ($1) a present, single-part movie or episode file lacks. Forced
// tracks only cover foreign dialogue, so they don't count as having one.
// Languages compare by their base code: a "pt-PT" track satisfies "pt-BR".
const missingSQL = `
	SELECT mf.id AS media_file_id, w.language, mf.created_at
	FROM media_files mf
	JOIN media_items mi ON mi.content_id = mf.content_id
	CROSS JOIN LATERAL (
		SELECT u.language, canonical_language_code(split_part(replace(u.language, '_', '-'), '-', 1)) AS base
		FROM unnest($1::text[]) AS u(language)
	) w
	WHERE mf.missing_since IS NULL
	  AND mf.extra_id IS NULL
	  AND mf.stand_in_for_file_id IS NULL
	  AND COALESCE(mf.presentation_part_total, 0) <= 1
	  AND NOT EXISTS (SELECT 1 FROM media_folders f WHERE f.id = mf.media_folder_id AND f.enabled = false)
	  AND (mi.type = 'movie' OR (mi.type = 'series' AND mf.episode_id IS NOT NULL))
	  AND NOT EXISTS (
		SELECT 1
		FROM (
			SELECT t->>'language' AS language, t->>'forced' AS forced
			FROM jsonb_array_elements(CASE WHEN jsonb_typeof(mf.subtitle_tracks) = 'array' THEN mf.subtitle_tracks ELSE '[]' END) t
			UNION ALL
			SELECT t->>'language', t->>'forced'
			FROM jsonb_array_elements(CASE WHEN jsonb_typeof(mf.external_subtitles) = 'array' THEN mf.external_subtitles ELSE '[]' END) t
			UNION ALL
			SELECT ds.language, 'false' FROM downloaded_subtitles ds WHERE ds.media_file_id = mf.id
		) have
		WHERE COALESCE(have.forced, 'false') <> 'true'
		  AND canonical_language_code(split_part(replace(have.language, '_', '-'), '-', 1)) = w.base
	  )`

// PGStore is the PostgreSQL Store.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore builds a PGStore.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// Due lists files never searched first, newest first, then the longest overdue.
func (s *PGStore) Due(ctx context.Context, languages []string, limit int) ([]Wanted, error) {
	return s.list(ctx, `
		SELECT m.media_file_id, m.language
		FROM (`+missingSQL+`) m
		LEFT JOIN subtitle_auto_downloads a ON a.media_file_id = m.media_file_id AND a.language = m.language
		WHERE a.media_file_id IS NULL
		   OR (a.outcome <> 'downloaded' AND a.next_attempt_at <= now() AND COALESCE(a.claimed_until, '-infinity') <= now())
		ORDER BY a.next_attempt_at NULLS FIRST, m.created_at DESC, m.media_file_id DESC
		LIMIT $2`, languages, limit)
}

func (s *PGStore) MissingFrom(ctx context.Context, fileID int, languages []string) ([]Wanted, error) {
	return s.list(ctx, `SELECT m.media_file_id, m.language FROM (`+missingSQL+` AND mf.id = $2) m`, languages, fileID)
}

// Untranscribed skips a file transcribed before, even if the transcript was
// deleted, and retries a failed one after a week.
func (s *PGStore) Untranscribed(ctx context.Context, languages []string, fileID, limit int) ([]Wanted, error) {
	return s.list(ctx, `
		SELECT m.media_file_id, m.language
		FROM (`+missingSQL+` AND ($2::int = 0 OR mf.id = $2)) m
		JOIN subtitle_auto_downloads a ON a.media_file_id = m.media_file_id AND a.language = m.language
		JOIN media_files f ON f.id = m.media_file_id
		WHERE a.outcome = 'not_found'
		  AND EXISTS (
			SELECT 1
			FROM jsonb_array_elements(CASE WHEN jsonb_typeof(f.audio_tracks) = 'array' THEN f.audio_tracks ELSE '[]' END) t
			WHERE canonical_language_code(split_part(replace(t->>'language', '_', '-'), '-', 1))
			    = canonical_language_code(split_part(replace(m.language, '_', '-'), '-', 1))
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM subtitle_ai_jobs j
			WHERE j.media_file_id = m.media_file_id AND j.kind = 'transcribe'
			  AND (j.status = 'completed' OR j.created_at > now() - interval '7 days')
		  )
		ORDER BY m.created_at DESC, m.media_file_id DESC
		LIMIT $3`, languages, fileID, limit)
}

func (s *PGStore) list(ctx context.Context, query string, args ...any) ([]Wanted, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list missing subtitles: %w", err)
	}
	wanted, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Wanted, error) {
		var w Wanted
		err := row.Scan(&w.FileID, &w.Language)
		return w, err
	})
	if err != nil {
		return nil, fmt.Errorf("list missing subtitles: %w", err)
	}
	return wanted, nil
}

// Claim lets a playback search again a day after a miss and ten minutes after
// a failure, sooner than the schedule would.
func (s *PGStore) Claim(ctx context.Context, wanted Wanted, playing bool, lease time.Duration) (bool, error) {
	var claimed bool
	err := s.pool.QueryRow(ctx, `
		INSERT INTO subtitle_auto_downloads AS a (media_file_id, language, claimed_until)
		VALUES ($1, $2, now() + $4::interval)
		ON CONFLICT (media_file_id, language) DO UPDATE
		SET claimed_until = now() + $4::interval
		WHERE a.outcome <> 'downloaded'
		  AND COALESCE(a.claimed_until, '-infinity') <= now()
		  AND (a.next_attempt_at <= now() OR ($3 AND a.last_attempt_at <= now() -
			CASE a.outcome WHEN 'failed' THEN interval '10 minutes' ELSE interval '1 day' END))
		RETURNING true`, wanted.FileID, wanted.Language, playing, lease).Scan(&claimed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim subtitle search: %w", err)
	}
	return claimed, nil
}

// Finish spaces repeat searches of a miss out from a week to three months.
func (s *PGStore) Finish(ctx context.Context, wanted Wanted, outcome Outcome) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE subtitle_auto_downloads
		SET outcome = $3::text,
		    misses = misses + CASE WHEN $3::text = 'not_found' THEN 1 ELSE 0 END,
		    last_attempt_at = now(),
		    next_attempt_at = now() + CASE
		        WHEN $3::text <> 'not_found' THEN $4::interval
		        WHEN misses = 0 THEN interval '7 days'
		        WHEN misses = 1 THEN interval '14 days'
		        WHEN misses = 2 THEN interval '30 days'
		        ELSE interval '90 days' END,
		    claimed_until = NULL
		WHERE media_file_id = $1 AND language = $2`, wanted.FileID, wanted.Language, string(outcome), failedRetry)
	if err != nil {
		return fmt.Errorf("record subtitle search: %w", err)
	}
	return nil
}

func (s *PGStore) Release(ctx context.Context, wanted Wanted) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE subtitle_auto_downloads SET claimed_until = NULL
		WHERE media_file_id = $1 AND language = $2`, wanted.FileID, wanted.Language)
	if err != nil {
		return fmt.Errorf("release subtitle search: %w", err)
	}
	return nil
}
