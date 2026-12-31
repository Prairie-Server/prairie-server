package settingread

import (
	"context"
	"errors"
	"maps"
	"testing"
)

type single struct {
	values map[string]string
	err    error
	gets   int
}

func (s *single) Get(_ context.Context, key string) (string, error) {
	s.gets++
	return s.values[key], s.err
}

type batched struct {
	single
	reads int
}

func (b *batched) GetMany(_ context.Context, keys ...string) (map[string]string, error) {
	b.reads++
	out := map[string]string{}
	for _, key := range keys {
		if value, ok := b.values[key]; ok {
			out[key] = value
		}
	}
	return out, b.err
}

func TestManyReadsEveryKey(t *testing.T) {
	stored := map[string]string{"a": "1", "b": "2"}
	want := map[string]string{"a": "1", "missing": ""}

	one := &single{values: stored}
	got, err := Many(t.Context(), one, "a", "missing")
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("key by key: got %v, %v", got, err)
	}

	many := &batched{single: single{values: stored}}
	got, err = Many(t.Context(), many, "a", "missing")
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("batched: got %v, %v", got, err)
	}
	if many.reads != 1 || many.gets != 0 {
		t.Fatalf("batched: %d batch reads and %d single reads, want 1 and 0", many.reads, many.gets)
	}
}

func TestManyFailsOnAnUnreadableKey(t *testing.T) {
	failed := errors.New("no database")
	for _, reader := range []Reader{&single{err: failed}, &batched{single: single{err: failed}}} {
		if got, err := Many(t.Context(), reader, "a"); !errors.Is(err, failed) || got != nil {
			t.Errorf("%T: got %v, %v", reader, got, err)
		}
	}
}

func TestManyWithoutKeysReadsNothing(t *testing.T) {
	many := &batched{}
	if _, err := Many(t.Context(), many); err != nil || many.reads != 0 {
		t.Fatalf("%d reads, %v", many.reads, err)
	}
}
