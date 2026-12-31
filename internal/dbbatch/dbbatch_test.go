package dbbatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var errInsert = errors.New("insert failed")

// fakeTx records the first argument of each statement in each batch, and fails
// the statement whose argument is failOn.
type fakeTx struct {
	pgx.Tx
	failOn int
	sent   [][]int
	closed int
}

func (tx *fakeTx) SendBatch(_ context.Context, b *pgx.Batch) pgx.BatchResults {
	var args []int
	for _, q := range b.QueuedQueries {
		args = append(args, q.Arguments[0].(int))
	}
	tx.sent = append(tx.sent, args)
	return &fakeResults{tx: tx, args: args}
}

type fakeResults struct {
	pgx.BatchResults
	tx   *fakeTx
	args []int
}

func (r *fakeResults) Exec() (pgconn.CommandTag, error) {
	arg := r.args[0]
	r.args = r.args[1:]
	if arg == r.tx.failOn {
		return pgconn.CommandTag{}, errInsert
	}
	return pgconn.CommandTag{}, nil
}

func (r *fakeResults) Close() error {
	r.tx.closed++
	return nil
}

func queued(n int) *Batch {
	var b Batch
	for i := range n {
		b.Queue("INSERT INTO t VALUES ($1)", i).OnError(func(err error) error {
			return fmt.Errorf("item %d: %w", i, err)
		})
	}
	return &b
}

func TestExecWithNothingQueuedDoesNotUseTheTransaction(t *testing.T) {
	var b Batch
	if err := b.Exec(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestExecKeepsOrderAcrossRoundTrips(t *testing.T) {
	tx := &fakeTx{failOn: -1}
	if err := queued(2*maxStatements+1).Exec(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if len(tx.sent) != 3 || len(tx.sent[0]) != maxStatements || len(tx.sent[2]) != 1 {
		t.Fatalf("got %d round trips, want 3 of at most %d statements", len(tx.sent), maxStatements)
	}
	if all := slices.Concat(tx.sent...); !slices.IsSorted(all) || len(all) != 2*maxStatements+1 {
		t.Fatalf("statements are missing or out of order")
	}
	if tx.closed != 3 {
		t.Fatalf("closed %d of 3 results", tx.closed)
	}
}

func TestExecStopsAtTheFirstFailure(t *testing.T) {
	tx := &fakeTx{failOn: 3}
	err := queued(maxStatements+1).Exec(t.Context(), tx)
	if !errors.Is(err, errInsert) || err.Error() != "item 3: insert failed" {
		t.Fatalf("got error %v", err)
	}
	if len(tx.sent) != 1 || tx.closed != 1 {
		t.Fatalf("sent %d batches and closed %d, want 1 and 1", len(tx.sent), tx.closed)
	}
}

func TestExecReturnsTheDatabaseErrorWithoutOnError(t *testing.T) {
	var b Batch
	b.Queue("INSERT INTO t VALUES ($1)", 1)
	if err := b.Exec(t.Context(), &fakeTx{failOn: 1}); err != errInsert { //nolint:errorlint // must be the same error, not wrapped
		t.Fatalf("got error %v", err)
	}
}
