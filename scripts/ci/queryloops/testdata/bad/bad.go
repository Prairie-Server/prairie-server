// Package bad queries while rows are open. A want comment holds the chain the
// report must show for the call on its line.
package bad

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type names interface {
	Name(ctx context.Context, id int) (string, error)
}

type repo struct {
	pool  *pgxpool.Pool
	names names
}

type nameStore struct{ pool *pgxpool.Pool }

func (s *nameStore) Name(ctx context.Context, id int) (string, error) {
	var name string
	err := s.pool.QueryRow(ctx, "SELECT name FROM names WHERE id = $1", id).Scan(&name)
	return name, err
}

func (r *repo) load(ctx context.Context, id int) error { return r.loadOne(ctx, id) }

func (r *repo) loadOne(ctx context.Context, id int) error {
	_, err := r.pool.Exec(ctx, "UPDATE items SET seen = true WHERE id = $1", id)
	return err
}

func (r *repo) inLoop(ctx context.Context) error {
	rows, err := r.pool.Query(ctx, "SELECT id FROM items")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if _, err := r.pool.Exec(ctx, "DELETE FROM items WHERE id = $1", id); err != nil { // want "r.pool.Exec runs"
			return err
		}
		if err := r.load(ctx, id); err != nil { // want "(*bad.repo).load > (*bad.repo).loadOne > r.pool.Exec"
			return err
		}
		if _, err := r.names.Name(ctx, id); err != nil { // want "(*bad.nameStore).Name > s.pool.QueryRow"
			return err
		}
		for range 2 {
			_ = r.loadOne(ctx, id) // want "(*bad.repo).loadOne > r.pool.Exec"
		}
	}
	return rows.Err()
}

func onTransaction(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, "SELECT id FROM items")
	if err != nil {
		return err
	}
	for {
		if !rows.Next() {
			break
		}
		_, _ = tx.Exec(ctx, "DELETE FROM items") // want "tx.Exec runs"
	}
	return rows.Err()
}

func (r *repo) inCallback(ctx context.Context) error {
	rows, err := r.pool.Query(ctx, "SELECT id FROM items")
	if err != nil {
		return err
	}
	var id int
	_, err = pgx.ForEachRow(rows, []any{&id}, func() error {
		return r.loadOne(ctx, id) // want "(*bad.repo).loadOne > r.pool.Exec"
	})
	return err
}

func inCollector(ctx context.Context, r *repo, rows pgx.Rows) ([]string, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		return r.names.Name(ctx, 1) // want "(*bad.nameStore).Name > s.pool.QueryRow"
	})
}

func standardLibrary(ctx context.Context, db *sql.DB, rows *sql.Rows) {
	for rows.Next() {
		_, _ = db.ExecContext(ctx, "DELETE FROM items") // want "db.ExecContext runs"
	}
}

func closedInOneBranch(ctx context.Context, r *repo, rows pgx.Rows) {
	for rows.Next() {
		if ctx.Err() != nil {
			rows.Close()
			_ = r.loadOne(ctx, 1)
			return
		}
		_ = r.loadOne(ctx, 2) // want "(*bad.repo).loadOne > r.pool.Exec"
	}
}
