// Package batchbad reads one item per turn of a loop.
package batchbad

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

func perItem(ctx context.Context, r *repo, ids []string) {
	for _, id := range ids {
		_, _ = r.get(ctx, id) // want "(*batchbad.repo).get runs its own query on each turn of this loop. Collect the keys first, call getMany once"
	}
}

func throughInterface(ctx context.Context, g getter, ids []string) {
	for i := range ids {
		_, _ = g.get(ctx, ids[i]) // want "call getMany once"
	}
}

type other struct{}

func (*other) getMany(ctx context.Context, ids []string) error { return ctx.Err() }

// The batch method of another type does not cover this loop.
func otherBatch(ctx context.Context, r *repo, o *other, ids []string) {
	_ = o.getMany(ctx, ids)
	for _, id := range ids {
		_, _ = r.get(ctx, id) // want "call getMany once"
	}
}

func derivedValue(ctx context.Context, g getter, items []item) {
	for _, it := range items {
		parent := "p" + it.parent
		func() {
			_, _ = g.get(ctx, parent) // want "call getMany once"
		}()
	}
}

// The loops set variables that were declared before them.
func declaredBefore(ctx context.Context, r *repo, ids []string) {
	var id string
	for _, id = range ids {
		_, _ = r.get(ctx, id) // want "call getMany once"
	}
	i := 0
	for ; i < len(ids); i++ {
		_, _ = r.get(ctx, ids[i]) // want "call getMany once"
	}
	for i = 0; i < len(ids); i += 2 {
		_, _ = r.get(ctx, ids[i]) // want "call getMany once"
	}
}

func copied(ctx context.Context, r *repo, ids []string, names func(string) string) {
	for _, id := range ids {
		same := id
		_, _ = r.get(ctx, same) // want "call getMany once"
		name := names("x")
		_, _ = r.get(ctx, name) // want "call getMany once"
	}
	for i := range 3 {
		first := ids[0]
		if i > 0 {
			first = ids[i]
		}
		_, _ = r.get(ctx, first) // want "call getMany once"
	}
}
