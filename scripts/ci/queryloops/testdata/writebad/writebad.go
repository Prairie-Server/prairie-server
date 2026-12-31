// Package writebad sends one statement per item on a transaction.
package writebad

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

const insert = `INSERT INTO t (id, n) VALUES ($1, $2)`

type item struct {
	id  string
	set bool
}

func perItem(ctx context.Context, tx pgx.Tx, ids []string) error {
	for i, id := range ids {
		if _, err := tx.Exec(ctx, insert, id, i); err != nil { // want "tx.Exec"
			return err
		}
	}
	return nil
}

func perKey(ctx context.Context, tx pgx.Tx, counts map[string]int) error {
	for id, n := range counts {
		_, err := tx.Exec(ctx, insert, id, n) // want "tx.Exec"
		if err != nil {
			return fmt.Errorf("insert %s: %w", id, err)
		}
	}
	return nil
}

// Values worked out from the item, and helpers without a query, change nothing.
func derived(ctx context.Context, tx pgx.Tx, items []item) error {
	for _, it := range items {
		if !it.set {
			continue
		}
		key := normalize(it.id)
		if _, err := tx.Exec(ctx, insert, key, 1); err != nil { // want "tx.Exec"
			return err
		}
	}
	return nil
}

func normalize(id string) string { return id + "!" }

// Two statements per item fit in one batch, in the same order.
func twoStatements(ctx context.Context, tx pgx.Tx, ids []string) error {
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `DELETE FROM t WHERE id = $1`, id); err != nil { // want "tx.Exec"
			return err
		}
		if _, err := tx.Exec(ctx, insert, id, 0); err != nil {
			return err
		}
	}
	return nil
}
