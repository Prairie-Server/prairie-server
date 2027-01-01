package guideprovider

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/tv"
)

// PgChannels lists the live channels in the database.
type PgChannels struct{ Pool *pgxpool.Pool }

// GuideChannels lists the live channels that are turned on. The station of a
// channel copied from the earlier Live TV is in the record of that copy.
func (p PgChannels) GuideChannels(ctx context.Context) ([]Channel, error) {
	rows, err := p.Pool.Query(ctx, `
		SELECT c.id::text, s.kind, COALESCE(c.number, ''), COALESCE(c.name, ''), COALESCE(c.callsign, ''),
			COALESCE((SELECT o.copied->>'station' FROM livetv_carryover o
				WHERE o.kind = 'station' AND o.new_id = c.id::text AND o.copied->>'station' <> ''
				ORDER BY o.legacy_id LIMIT 1), ''),
			COALESCE(c.guide_source_id::text, ''), COALESCE(c.guide_channel_key, ''), COALESCE(c.guide_match, '')
		FROM tv_channels c JOIN tv_sources s ON s.id = c.source_id
		WHERE c.source_id <> $1 AND c.enabled AND c.present
		ORDER BY c.id`, tv.ScheduledSourceID)
	if err != nil {
		return nil, fmt.Errorf("read the live channels: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Channel])
}
