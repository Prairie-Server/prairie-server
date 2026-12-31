// Package dbbatch sends the statements of a loop to PostgreSQL together, so
// that writing many items does not cost a round trip for each one.
package dbbatch

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// maxStatements bounds one round trip. pgx builds a whole batch in memory, and a
// guide refresh can write a hundred thousand programs.
const maxStatements = 1000

// Batch collects statements to run in order in one transaction. The zero value
// is ready to use.
type Batch struct {
	statements []*Statement
}

// Statement is one queued statement.
type Statement struct {
	sql     string
	args    []any
	onError func(error) error
}

// Queue adds a statement. Nothing is sent until Exec.
func (b *Batch) Queue(sql string, args ...any) *Statement {
	s := &Statement{sql: sql, args: args}
	b.statements = append(b.statements, s)
	return s
}

// OnError sets how Exec reports a failure of this statement, for a message that
// names the item. Exec returns the database error as it is without it.
func (s *Statement) OnError(wrap func(error) error) {
	s.onError = wrap
}

// Exec runs the queued statements in order and returns the error of the first
// one that fails. Those after it do not run. With nothing queued it does not
// touch the database.
//
// It takes a transaction and not a pool, because a caller that fails halfway has
// to be able to roll back the statements that did run.
func (b *Batch) Exec(ctx context.Context, tx pgx.Tx) error {
	for start := 0; start < len(b.statements); start += maxStatements {
		end := min(start+maxStatements, len(b.statements))
		if err := send(ctx, tx, b.statements[start:end]); err != nil {
			return err
		}
	}
	return nil
}

func send(ctx context.Context, tx pgx.Tx, statements []*Statement) error {
	batch := &pgx.Batch{}
	for _, s := range statements {
		batch.Queue(s.sql, s.args...)
	}
	results := tx.SendBatch(ctx, batch)
	for _, s := range statements {
		if _, err := results.Exec(); err != nil {
			_ = results.Close() // reports the same error again
			if s.onError != nil {
				return s.onError(err)
			}
			return err
		}
	}
	return results.Close()
}
