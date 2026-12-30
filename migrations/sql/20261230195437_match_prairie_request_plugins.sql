-- +goose Up
-- 20261118070115 recorded the plugin behind each request server, but its
-- allowlist for servers whose installation is gone names the routers as
-- silo.requests.*. Prairie installs them as prairie.requests.*, so those
-- servers kept an empty plugin_id and reinstalling the plugin never rebinds
-- them.
--
-- A database that ran 20261118070115 under Silo can also hold the old names,
-- because the rename in 20260726223939 does not touch this column. Rename them
-- unless that plugin is still installed under its old name.
UPDATE public.request_integrations i
SET plugin_id = replace(i.plugin_id, 'silo.', 'prairie.')
WHERE i.plugin_id IN ('silo.requests.arr', 'silo.requests.seerr')
  AND NOT EXISTS (
      SELECT 1 FROM public.plugin_installations p WHERE p.plugin_id = i.plugin_id);

-- Repeat the inference with the names Prairie uses, under the same rule: only
-- the sole installed plugin offering the capability, and only if it is the
-- official router for it. A server whose router is not installed when this runs
-- stays empty, because nothing shows which plugin its API key belongs to.
WITH inferred AS (
    SELECT i.id, min(p.plugin_id) AS plugin_id, count(DISTINCT p.plugin_id) AS matches
    FROM public.request_integrations i
    JOIN public.plugin_capabilities pc
      ON pc.capability_type = 'request_router.v1'
     AND pc.capability_id = i.capability_id
    JOIN public.plugin_installations p
      ON p.id = pc.plugin_installation_id
    WHERE i.plugin_id = ''
      AND i.installation_id IS NOT NULL
    GROUP BY i.id
)
UPDATE public.request_integrations i
SET plugin_id = inferred.plugin_id
FROM inferred
WHERE i.id = inferred.id
  AND inferred.matches = 1
  AND (i.capability_id, inferred.plugin_id) IN (
      ('arr', 'prairie.requests.arr'),
      ('seerr', 'prairie.requests.seerr'));

-- +goose Down
-- Data repair only. The repaired rows cannot be told apart from rows that
-- already held these names, so there is nothing safe to restore.
SELECT 1;
