-- +goose Up
-- What the server has copied from the old Live TV tables into tv_sources and
-- tv_channels. The copy itself is Go code, because a source's address is
-- encrypted. A row names the old tuner or channel, the row it became, and the
-- old values as they were copied, so that a later start passes on only what
-- was changed on the old page since then and never undoes a change made on
-- the new one. The old tables are not changed.
CREATE TABLE public.livetv_carryover (
    kind text NOT NULL CONSTRAINT livetv_carryover_kind_check CHECK (kind IN ('tuner', 'channel', 'done')),
    legacy_id text NOT NULL,
    new_id text NOT NULL DEFAULT '',
    copied jsonb NOT NULL DEFAULT '{}'::jsonb,
    updated_at timestamp with time zone NOT NULL DEFAULT now(),
    CONSTRAINT livetv_carryover_pkey PRIMARY KEY (kind, legacy_id)
);

-- +goose Down
DROP TABLE IF EXISTS public.livetv_carryover;
