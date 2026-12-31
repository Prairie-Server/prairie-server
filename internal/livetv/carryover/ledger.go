package carryover

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/database/pglock"
	"github.com/prairie-server/prairie-server/internal/secret"
)

// advisoryLock keeps two servers on one database from copying at once. It
// spells PRLTCOPY.
const advisoryLock int64 = 0x50524C54434F5059

// PgLock takes the copy for this server.
func PgLock(pool *pgxpool.Pool) func(context.Context) (func(), bool, error) {
	return func(ctx context.Context) (func(), bool, error) {
		lock, taken, err := pglock.TryAcquire(ctx, pool, advisoryLock)
		if err != nil || !taken {
			return nil, false, err
		}
		return func() { _ = lock.Release(context.WithoutCancel(ctx)) }, true, nil
	}
}

// PgLedger is the record in livetv_carryover. A tuner's address is sealed
// there, as it is in its source.
type PgLedger struct {
	Pool   *pgxpool.Pool
	Cipher *secret.Cipher
}

func addressAAD(legacyID string) string {
	return secret.RowAAD("livetv_carryover", "copied", legacyID)
}

func (l PgLedger) Finished(ctx context.Context) (bool, error) {
	var done bool
	err := l.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM livetv_carryover WHERE kind = 'done')`).Scan(&done)
	return done, err
}

func (l PgLedger) Finish(ctx context.Context) error {
	_, err := l.Pool.Exec(ctx, `INSERT INTO livetv_carryover (kind, legacy_id) VALUES ('done', '') ON CONFLICT DO NOTHING`)
	return err
}

func (l PgLedger) Tuners(ctx context.Context) (map[string]CopiedTuner, error) {
	out := map[string]CopiedTuner{}
	err := l.each(ctx, `SELECT legacy_id, new_id, copied FROM livetv_carryover WHERE kind = 'tuner'`, func(id, newID string, copied []byte) error {
		var tuner CopiedTuner
		if err := json.Unmarshal(copied, &tuner); err != nil {
			return err
		}
		tuner.SourceID = newID
		address, err := l.Cipher.Decrypt(tuner.Address, addressAAD(id))
		tuner.Address, tuner.AddressUnknown = address, err != nil
		out[id] = tuner
		return nil
	})
	return out, err
}

func (l PgLedger) SaveTuner(ctx context.Context, legacyID string, tuner CopiedTuner) error {
	if tuner.AddressUnknown {
		// The sealed address stays as it is stored.
		_, err := l.Pool.Exec(ctx, `UPDATE livetv_carryover
			SET copied = copied || jsonb_build_object('lineup', $2::text), updated_at = now()
			WHERE kind = 'tuner' AND legacy_id = $1`, legacyID, tuner.Lineup)
		return err
	}
	sealed, err := l.Cipher.Encrypt(tuner.Address, addressAAD(legacyID))
	if err != nil {
		return err
	}
	tuner.Address = sealed
	copied, _ := json.Marshal(tuner) // plain strings and booleans cannot fail
	_, err = l.Pool.Exec(ctx, `INSERT INTO livetv_carryover (kind, legacy_id, new_id, copied) VALUES ('tuner', $1, $2, $3)
		ON CONFLICT (kind, legacy_id) DO UPDATE SET new_id = EXCLUDED.new_id, copied = EXCLUDED.copied, updated_at = now()`,
		legacyID, tuner.SourceID, copied)
	return err
}

func (l PgLedger) Channels(ctx context.Context) (map[string]CopiedChannel, error) {
	out := map[string]CopiedChannel{}
	err := l.each(ctx, `SELECT legacy_id, new_id, copied FROM livetv_carryover WHERE kind = 'channel'`, func(id, newID string, copied []byte) error {
		var channel CopiedChannel
		if err := json.Unmarshal(copied, &channel); err != nil {
			return err
		}
		channel.ChannelID = newID
		out[id] = channel
		return nil
	})
	return out, err
}

func (l PgLedger) SaveChannels(ctx context.Context, channels map[string]CopiedChannel) error {
	var ids, newIDs, copied []string
	for id, channel := range channels {
		encoded, _ := json.Marshal(channel) // plain strings and booleans cannot fail
		ids, newIDs, copied = append(ids, id), append(newIDs, channel.ChannelID), append(copied, string(encoded))
	}
	_, err := l.Pool.Exec(ctx, `INSERT INTO livetv_carryover (kind, legacy_id, new_id, copied)
		SELECT 'channel', c.id, c.new_id, c.copied::jsonb FROM unnest($1::text[], $2::text[], $3::text[]) AS c(id, new_id, copied)
		ON CONFLICT (kind, legacy_id) DO UPDATE SET new_id = EXCLUDED.new_id, copied = EXCLUDED.copied, updated_at = now()`,
		ids, newIDs, copied)
	return err
}

func (l PgLedger) each(ctx context.Context, query string, row func(id, newID string, copied []byte) error) error {
	rows, err := l.Pool.Query(ctx, query)
	if err != nil {
		return fmt.Errorf("read what was carried over: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id, newID string
			copied    []byte
		)
		if err := rows.Scan(&id, &newID, &copied); err != nil {
			return err
		}
		if err := row(id, newID, copied); err != nil {
			return err
		}
	}
	return rows.Err()
}
