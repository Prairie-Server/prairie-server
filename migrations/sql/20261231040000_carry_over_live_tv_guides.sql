-- +goose Up
-- The server also copies the old guide sources into tv_epg_sources. A 'guide'
-- row names the old guide source and the one it became; a 'station' row the
-- old channel, the channel it became and the provider station it was matched
-- to; 'guide_done' ends the copying. The old tables are not changed.
ALTER TABLE public.livetv_carryover
    DROP CONSTRAINT livetv_carryover_kind_check,
    ADD CONSTRAINT livetv_carryover_kind_check
        CHECK (kind IN ('tuner', 'channel', 'done', 'guide', 'station', 'guide_done'));

-- +goose Down
DELETE FROM public.livetv_carryover WHERE kind IN ('guide', 'station', 'guide_done');
ALTER TABLE public.livetv_carryover
    DROP CONSTRAINT livetv_carryover_kind_check,
    ADD CONSTRAINT livetv_carryover_kind_check CHECK (kind IN ('tuner', 'channel', 'done'));
