package trailers

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore records downloaded trailers in Postgres.
type PGStore struct{ pool *pgxpool.Pool }

func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// Candidates returns one trailer for each movie and series that has a file in
// an enabled library and no stored trailer. Trailers never tried come first,
// newest files first, then failed ones by how long they have been due, so
// failures cannot keep others from their turn. An official trailer is
// preferred. One that failed is skipped until its wait is over, so the title's
// next trailer gets its turn.
func (s *PGStore) Candidates(ctx context.Context, now time.Time, limit int) ([]Candidate, error) {
	rows, err := s.pool.Query(ctx, `
		WITH titles AS (
			SELECT mi.content_id, max(mf.created_at) AS newest
			FROM media_files mf
			JOIN media_items mi ON mi.content_id = mf.content_id
			WHERE mf.missing_since IS NULL AND mf.extra_id IS NULL AND mf.stand_in_for_file_id IS NULL
			  AND mi.type IN ('movie', 'series')
			  AND NOT EXISTS (SELECT 1 FROM media_folders f WHERE f.id = mf.media_folder_id AND f.enabled = false)
			  AND NOT EXISTS (
				SELECT 1 FROM item_videos v
				JOIN trailer_downloads d ON d.site = v.site AND d.site_key = v.site_key
				WHERE v.content_id = mi.content_id AND v.kind = 'trailer' AND d.status = 'ready')
			GROUP BY mi.content_id
		), picks AS (
			SELECT v.site_key, v.attempts, v.next_attempt_at, max(t.newest) AS newest
			FROM titles t
			JOIN LATERAL (
				SELECT v.site_key, COALESCE(d.attempts, 0) AS attempts, d.next_attempt_at
				FROM item_videos v
				LEFT JOIN trailer_downloads d ON d.site = v.site AND d.site_key = v.site_key
				WHERE v.content_id = t.content_id AND v.site = $1 AND v.kind = 'trailer'
				  AND (d.next_attempt_at IS NULL OR d.next_attempt_at <= $2)
				ORDER BY v.is_official DESC, v.sort_order, v.id
				LIMIT 1
			) v ON true
			GROUP BY v.site_key, v.attempts, v.next_attempt_at
		)
		SELECT site_key, attempts FROM picks
		ORDER BY next_attempt_at NULLS FIRST, newest DESC, site_key LIMIT $3`,
		SiteYouTube, now, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Candidate, error) {
		var c Candidate
		err := row.Scan(&c.SiteKey, &c.Attempts)
		return c, err
	})
}

// Ready returns every stored trailer, oldest first.
func (s *PGStore) Ready(ctx context.Context) ([]Download, error) {
	return s.list(ctx, `SELECT site_key, file_name, folder_id, size_bytes, COALESCE(downloaded_at, created_at)
		FROM trailer_downloads WHERE site = $1 AND status = 'ready' ORDER BY 5, 1`)
}

// Unused returns the stored trailers no title in a library names any more. A
// title keeps its catalog entry after it leaves its last library. Turning a
// library off, or files going missing for a while, does not count as leaving.
func (s *PGStore) Unused(ctx context.Context) ([]Download, error) {
	return s.list(ctx, `SELECT d.site_key, d.file_name, d.folder_id, d.size_bytes, COALESCE(d.downloaded_at, d.created_at)
		FROM trailer_downloads d
		WHERE d.site = $1 AND d.status = 'ready'
		  AND NOT EXISTS (
			SELECT 1 FROM item_videos v
			WHERE v.site = d.site AND v.site_key = d.site_key
			  AND (EXISTS (SELECT 1 FROM media_item_libraries l WHERE l.content_id = v.content_id)
			    OR EXISTS (SELECT 1 FROM media_files mf WHERE mf.content_id = v.content_id)))
		ORDER BY 5, 1`)
}

func (s *PGStore) list(ctx context.Context, sql string) ([]Download, error) {
	rows, err := s.pool.Query(ctx, sql, SiteYouTube)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanDownload)
}

func scanDownload(row pgx.CollectableRow) (Download, error) {
	var d Download
	err := row.Scan(&d.SiteKey, &d.FileName, &d.FolderID, &d.Size, &d.DownloadedAt)
	return d, err
}

// ForItem returns the stored copy of a trailer contentID names. The caller
// checks that the viewer can see the item.
func (s *PGStore) ForItem(ctx context.Context, contentID, siteKey string) (Download, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.site_key, d.file_name, d.folder_id, d.size_bytes, COALESCE(d.downloaded_at, d.created_at)
		FROM trailer_downloads d
		WHERE d.site = $1 AND d.site_key = $2 AND d.status = 'ready'
		  AND EXISTS (SELECT 1 FROM item_videos v WHERE v.content_id = $3 AND v.site = d.site AND v.site_key = d.site_key)`,
		SiteYouTube, siteKey, contentID)
	if err != nil {
		return Download{}, err
	}
	d, err := pgx.CollectExactlyOneRow(rows, scanDownload)
	if errors.Is(err, pgx.ErrNoRows) {
		return Download{}, ErrNotFound
	}
	return d, err
}

func (s *PGStore) MarkReady(ctx context.Context, d Download) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO trailer_downloads (site, site_key, status, file_name, folder_id, size_bytes, downloaded_at)
		VALUES ($1, $2, 'ready', $3, $4, $5, $6)
		ON CONFLICT (site, site_key) DO UPDATE SET status = 'ready', file_name = EXCLUDED.file_name, folder_id = EXCLUDED.folder_id,
			size_bytes = EXCLUDED.size_bytes, downloaded_at = EXCLUDED.downloaded_at,
			attempts = 0, last_error = '', next_attempt_at = NULL, updated_at = now()`,
		SiteYouTube, d.SiteKey, d.FileName, d.FolderID, d.Size, d.DownloadedAt)
	return err
}

func (s *PGStore) MarkFailed(ctx context.Context, siteKey, message string, attempts int, next time.Time) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO trailer_downloads (site, site_key, status, attempts, last_error, next_attempt_at)
		VALUES ($1, $2, 'failed', $3, $4, $5)
		ON CONFLICT (site, site_key) DO UPDATE SET status = 'failed', file_name = '', folder_id = '', size_bytes = 0, downloaded_at = NULL,
			attempts = EXCLUDED.attempts, last_error = EXCLUDED.last_error,
			next_attempt_at = EXCLUDED.next_attempt_at, updated_at = now()`,
		SiteYouTube, siteKey, attempts, message, next)
	return err
}

func (s *PGStore) Delete(ctx context.Context, siteKey string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM trailer_downloads WHERE site = $1 AND site_key = $2`, SiteYouTube, siteKey)
	return err
}
