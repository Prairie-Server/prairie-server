-- 20261011201709_local_metadata_default_on turns the built-in NFO provider on
-- for 'silo.builtin'. Prairie renamed that installation to 'prairie.builtin' in
-- 20260726223939, so there it matched nothing: local metadata stayed off by
-- default and off in every existing library. This applies the same two steps to
-- 'prairie.builtin'. Its chain reordering matched on kind and did run.
--
-- Rows it enables are marked in the earlier migration's backup table
-- (up_enabled without enabled), so both Downs can tell them apart from rows an
-- admin had turned on.

-- +goose Up
UPDATE plugin_capabilities pc
SET metadata = jsonb_set(pc.metadata, '{default_enabled}', 'true'::jsonb)
FROM plugin_installations pi
WHERE pc.plugin_installation_id = pi.id
  AND pi.plugin_id = 'prairie.builtin' AND pi.kind = 'builtin'
  AND pc.capability_type = 'metadata_provider.v1' AND pc.capability_id = 'nfo';

WITH enabled_rows AS (
    UPDATE library_provider_chains c
    SET enabled = true
    FROM plugin_installations pi
    WHERE c.plugin_installation_id = pi.id
      AND pi.plugin_id = 'prairie.builtin' AND pi.kind = 'builtin'
      AND c.capability_id = 'nfo'
      AND NOT c.enabled
    RETURNING c.media_folder_id, c.plugin_installation_id, c.capability_id, c.content_level
)
UPDATE local_metadata_default_on_chain_backup b
SET up_enabled = true
FROM enabled_rows e
WHERE b.media_folder_id = e.media_folder_id
  AND b.plugin_installation_id = e.plugin_installation_id
  AND b.capability_id = e.capability_id
  AND b.content_level = e.content_level;

-- +goose Down
-- Back to opt-in. Rows the Up enabled, and rows added since the earlier
-- migration's snapshot, are disabled.
-- The startup sync copies a legacy ('') chain to each level without a snapshot.
-- Give each copy the legacy row's snapshot, as the earlier Down does, so a
-- library that had NFO on keeps it.
INSERT INTO local_metadata_default_on_chain_backup
    (media_folder_id, plugin_installation_id, capability_id, content_level, priority, enabled, up_priority, up_enabled)
SELECT c.media_folder_id, c.plugin_installation_id, c.capability_id, c.content_level,
       l.priority, l.enabled, l.up_priority, l.up_enabled
FROM library_provider_chains c
JOIN local_metadata_default_on_chain_backup l
  ON l.media_folder_id = c.media_folder_id
 AND l.plugin_installation_id = c.plugin_installation_id
 AND l.capability_id = c.capability_id
 AND l.content_level = ''
WHERE c.content_level <> ''
ON CONFLICT DO NOTHING;

UPDATE plugin_capabilities pc
SET metadata = jsonb_set(pc.metadata, '{default_enabled}', 'false'::jsonb)
FROM plugin_installations pi
WHERE pc.plugin_installation_id = pi.id
  AND pi.plugin_id = 'prairie.builtin' AND pi.kind = 'builtin'
  AND pc.capability_type = 'metadata_provider.v1' AND pc.capability_id = 'nfo';

UPDATE library_provider_chains c
SET enabled = false
FROM plugin_installations pi
WHERE c.plugin_installation_id = pi.id
  AND pi.plugin_id = 'prairie.builtin' AND pi.kind = 'builtin'
  AND c.capability_id = 'nfo'
  AND c.enabled
  AND NOT EXISTS (
      SELECT 1 FROM local_metadata_default_on_chain_backup b
      WHERE b.media_folder_id = c.media_folder_id
        AND b.plugin_installation_id = c.plugin_installation_id
        AND b.capability_id = c.capability_id
        AND b.content_level = c.content_level
        AND NOT (b.up_enabled AND NOT b.enabled)
  );

UPDATE local_metadata_default_on_chain_backup b
SET up_enabled = false
FROM plugin_installations pi
WHERE b.plugin_installation_id = pi.id
  AND pi.plugin_id = 'prairie.builtin' AND pi.kind = 'builtin'
  AND b.capability_id = 'nfo'
  AND NOT b.enabled;
