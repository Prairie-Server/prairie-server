// Package good holds what openrows must accept.
package good

import (
	"bufio"
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type repo struct{ pool *pgxpool.Pool }

func (r *repo) load(ctx context.Context, ids []int) error {
	_, err := r.pool.Exec(ctx, "UPDATE items SET seen = true WHERE id = ANY($1)", ids)
	return err
}

// The fix the report asks for.
func (r *repo) afterLoop(ctx context.Context) error {
	rows, err := r.pool.Query(ctx, "SELECT id FROM items")
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, double(id))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return r.load(ctx, ids)
}

func double(id int) int { return 2 * id }

// Each turn opens and finishes its own rows.
func (r *repo) pages(ctx context.Context) error {
	for {
		rows, err := r.pool.Query(ctx, "SELECT id FROM items LIMIT 100")
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int])
		if err != nil || len(ids) == 0 {
			return err
		}
		if err := r.load(ctx, ids); err != nil {
			return err
		}
	}
}

func (r *repo) closedFirst(ctx context.Context, rows pgx.Rows) error {
	for rows.Next() {
		rows.Close()
		return r.load(ctx, nil)
	}
	return rows.Err()
}

// A sent batch reads its results on the connection it already has.
func batchResults(rows pgx.Rows, results pgx.BatchResults) {
	for rows.Next() {
		_, _ = results.Exec()
	}
}

// Queueing a statement, and saying what handles its result, sends nothing.
func queued(rows pgx.Rows, batch *pgx.Batch) {
	for rows.Next() {
		batch.Queue("UPDATE items SET seen = true").Exec(func(pgconn.CommandTag) error { return nil })
	}
}

// Scanning lines is not reading rows.
func (r *repo) lines(ctx context.Context, lines *bufio.Scanner) {
	for lines.Scan() {
		_ = r.load(ctx, nil)
	}
}
