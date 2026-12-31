// Package settingread reads several server settings in one query.
package settingread

import "context"

// Reader reads one setting. A key without a row reads as "".
type Reader interface {
	Get(ctx context.Context, key string) (string, error)
}

type manyReader interface {
	GetMany(ctx context.Context, keys ...string) (map[string]string, error)
}

// Many returns the value of every key, "" for one without a row. It uses one
// query when settings has GetMany, as the server settings repositories do, and
// reads key by key otherwise. One key that cannot be read fails them all.
func Many(ctx context.Context, settings Reader, keys ...string) (map[string]string, error) {
	values := make(map[string]string, len(keys))
	if len(keys) == 0 {
		return values, nil
	}
	if many, ok := settings.(manyReader); ok {
		stored, err := many.GetMany(ctx, keys...)
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			values[key] = stored[key]
		}
		return values, nil
	}
	for _, key := range keys {
		value, err := settings.Get(ctx, key)
		if err != nil {
			return nil, err
		}
		values[key] = value
	}
	return values, nil
}
