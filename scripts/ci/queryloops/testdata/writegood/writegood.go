// Package writegood holds write loops that a batch cannot replace as they are.
package writegood

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const insert = `INSERT INTO t (id) VALUES ($1)`

func batched(ctx context.Context, tx pgx.Tx, ids []string) error {
	batch := &pgx.Batch{}
	for _, id := range ids {
		batch.Queue(insert, id)
	}
	return tx.SendBatch(ctx, batch).Close()
}

// The loop acts on what each statement did.
func usesResult(ctx context.Context, tx pgx.Tx, ids []string) (int64, error) {
	var changed int64
	for _, id := range ids {
		tag, err := tx.Exec(ctx, insert, id)
		if err != nil {
			return 0, err
		}
		changed += tag.RowsAffected()
	}
	return changed, nil
}

func retry(ctx context.Context, tx pgx.Tx, id string) error {
	var err error
	for range 3 {
		if _, err = tx.Exec(ctx, insert, id); err == nil {
			return nil
		}
	}
	return err
}

func sameValue(ctx context.Context, tx pgx.Tx, ids []string, id string) error {
	for range ids {
		if _, err := tx.Exec(ctx, insert, id); err != nil {
			return err
		}
	}
	return nil
}

func fixedList(ctx context.Context, tx pgx.Tx) error {
	for _, id := range []string{"a", "b"} {
		if _, err := tx.Exec(ctx, insert, id); err != nil {
			return err
		}
	}
	return nil
}

func chunks(ctx context.Context, tx pgx.Tx, ids []string) error {
	for chunk := range slices.Chunk(ids, 100) {
		if _, err := tx.Exec(ctx, `DELETE FROM t WHERE id = ANY($1)`, chunk); err != nil {
			return err
		}
	}
	return nil
}

func otherStatements(ctx context.Context, tx pgx.Tx, tables []string) error {
	for _, table := range tables {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE id = $1", table); err != nil {
			return err
		}
	}
	return nil
}

// Each statement commits on its own, so one failure leaves the others in place.
func onPool(ctx context.Context, pool *pgxpool.Pool, ids []string) error {
	for _, id := range ids {
		if _, err := pool.Exec(ctx, insert, id); err != nil {
			return err
		}
	}
	return nil
}

// The count has to see the row written just before it.
func readsBack(ctx context.Context, tx pgx.Tx, ids []string) (n int, err error) {
	for _, id := range ids {
		if _, err = tx.Exec(ctx, insert, id); err != nil {
			return 0, err
		}
		if n, err = count(ctx, tx); err != nil {
			return 0, err
		}
	}
	return n, nil
}

func count(ctx context.Context, tx pgx.Tx) (n int, err error) {
	err = tx.QueryRow(ctx, `SELECT count(*) FROM t`).Scan(&n)
	return n, err
}
