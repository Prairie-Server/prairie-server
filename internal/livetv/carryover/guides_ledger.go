package carryover

import (
	"context"
	"encoding/json"
	"fmt"
)

func (l PgLedger) GuidesFinished(ctx context.Context) (bool, error) {
	var done bool
	err := l.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM livetv_carryover WHERE kind = 'guide_done')`).Scan(&done)
	return done, err
}

func (l PgLedger) FinishGuides(ctx context.Context) error {
	_, err := l.Pool.Exec(ctx, `INSERT INTO livetv_carryover (kind, legacy_id) VALUES ('guide_done', '') ON CONFLICT DO NOTHING`)
	return err
}

func (l PgLedger) Guides(ctx context.Context) (map[string]CopiedGuide, error) {
	out := map[string]CopiedGuide{}
	err := l.each(ctx, `SELECT legacy_id, new_id, copied FROM livetv_carryover WHERE kind = 'guide'`, func(id, newID string, copied []byte) error {
		var guide CopiedGuide
		if err := json.Unmarshal(copied, &guide); err != nil {
			return err
		}
		guide.SourceID = newID
		config, err := l.Cipher.Decrypt(guide.Config, addressAAD(id))
		guide.Config, guide.ConfigUnknown = config, err != nil
		out[id] = guide
		return nil
	})
	return out, err
}

func (l PgLedger) SaveGuide(ctx context.Context, legacyID string, guide CopiedGuide) error {
	sealed, err := l.Cipher.Encrypt(guide.Config, addressAAD(legacyID))
	if err != nil {
		return fmt.Errorf("seal the guide source's config: %w", err)
	}
	guide.Config = sealed
	copied, err := json.Marshal(guide)
	if err != nil {
		return err
	}
	_, err = l.Pool.Exec(ctx, `INSERT INTO livetv_carryover (kind, legacy_id, new_id, copied) VALUES ('guide', $1, $2, $3::jsonb)
		ON CONFLICT (kind, legacy_id) DO UPDATE SET new_id = EXCLUDED.new_id, copied = EXCLUDED.copied, updated_at = now()`,
		legacyID, guide.SourceID, string(copied))
	return err
}

func (l PgLedger) Stations(ctx context.Context) (map[string]Station, error) {
	out := map[string]Station{}
	err := l.each(ctx, `SELECT legacy_id, new_id, copied FROM livetv_carryover WHERE kind = 'station'`, func(id, newID string, copied []byte) error {
		station := Station{ChannelID: newID}
		if err := json.Unmarshal(copied, &station); err != nil {
			return err
		}
		out[id] = station
		return nil
	})
	return out, err
}

func (l PgLedger) SaveStations(ctx context.Context, stations map[string]Station) error {
	var ids, channels, copied []string
	for id, station := range stations {
		text, err := json.Marshal(station)
		if err != nil {
			return err
		}
		ids, channels, copied = append(ids, id), append(channels, station.ChannelID), append(copied, string(text))
	}
	_, err := l.Pool.Exec(ctx, `INSERT INTO livetv_carryover (kind, legacy_id, new_id, copied)
		SELECT 'station', c.id, c.new_id, c.copied::jsonb FROM unnest($1::text[], $2::text[], $3::text[]) AS c(id, new_id, copied)
		ON CONFLICT (kind, legacy_id) DO UPDATE SET new_id = EXCLUDED.new_id, copied = EXCLUDED.copied, updated_at = now()`, ids, channels, copied)
	return err
}
