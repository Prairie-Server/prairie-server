// Package batchgood reads items without one query per turn of a loop.
package batchgood

import "context"

type item struct{ id, parent string }

type repo struct{}

// get reads one item.
//
//prairie:batch getMany
func (*repo) get(ctx context.Context, id string) (*item, error) { return nil, ctx.Err() }

func (*repo) getMany(ctx context.Context, ids []string) (map[string]*item, error) {
	return nil, ctx.Err()
}

type getter interface {
	get(ctx context.Context, id string) (*item, error)
}

func batched(ctx context.Context, r *repo, ids []string) {
	found, _ := r.getMany(ctx, ids)
	for _, id := range ids {
		_ = found[id]
	}
}

// The range expression runs once.
func rangeExpression(ctx context.Context, r *repo, id string) {
	for _, c := range must(r.get(ctx, id)).id {
		_ = c
	}
}

func must(it *item, _ error) *item { return it }

// A retry asks for the same item each time.
func retry(ctx context.Context, r *repo, id string) {
	for range 3 {
		if _, err := r.get(ctx, id); err == nil {
			return
		}
	}
	for range 3 {
		same := id
		_, _ = r.get(ctx, same)
	}
}

// A reader without the batch method is read one by one.
func fallback(ctx context.Context, g getter, ids []string) {
	if batch, ok := g.(interface {
		getMany(ctx context.Context, ids []string) (map[string]*item, error)
	}); ok {
		_, _ = batch.getMany(ctx, ids)
		return
	}
	for _, id := range ids {
		_, _ = g.get(ctx, id)
	}
}
