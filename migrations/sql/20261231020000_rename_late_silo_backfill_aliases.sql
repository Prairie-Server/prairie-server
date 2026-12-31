-- +goose Up
-- The alias backfill kept writing silo.backfill after the rebrand renamed the
-- stored rows to prairie.backfill. provider is part of the unique key, so a
-- later run could store the same alias under both ids. Drop the copies, then
-- rename what is left.
DELETE FROM public.media_item_aliases stale
USING public.media_item_aliases keeper
WHERE stale.provider = 'silo.backfill'
  AND keeper.provider = 'prairie.backfill'
  AND keeper.content_id = stale.content_id
  AND keeper.normalized_title = stale.normalized_title
  AND keeper.language = stale.language
  AND keeper.kind = stale.kind
  AND keeper.snapshot_language IS NOT DISTINCT FROM stale.snapshot_language;

UPDATE public.media_item_aliases
SET provider = 'prairie.backfill'
WHERE provider = 'silo.backfill';

-- +goose Down
-- prairie.backfill is the id these rows should have had; nothing to restore.
SELECT 1;
