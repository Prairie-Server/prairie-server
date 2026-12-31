-- +goose Up
-- Recordings of live channels (tv_channels) and the rules that schedule them.
-- A recording outlives the guide row and the channel it was made from, so it
-- keeps its own copy of what it shows and has no foreign key to either.
CREATE TABLE public.dvr_series_rules (
    id text PRIMARY KEY,
    user_id integer REFERENCES public.users (id) ON DELETE CASCADE,
    profile_id text NOT NULL DEFAULT '',
    series_id text NOT NULL DEFAULT '',
    channel_id text,
    title_match text NOT NULL DEFAULT '',
    new_only boolean NOT NULL DEFAULT false,
    -- 0 keeps every recording.
    keep_last integer NOT NULL DEFAULT 0,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT dvr_series_rules_keep_last_check CHECK (keep_last >= 0),
    CONSTRAINT dvr_series_rules_match_check CHECK (series_id <> '' OR channel_id IS NOT NULL OR title_match <> '')
);

CREATE INDEX dvr_series_rules_owner_idx ON public.dvr_series_rules (user_id, profile_id);

CREATE TABLE public.dvr_recordings (
    id text PRIMARY KEY,
    -- Null once the account is gone: its finished recordings stay.
    user_id integer REFERENCES public.users (id) ON DELETE SET NULL,
    profile_id text NOT NULL DEFAULT '',
    series_rule_id text REFERENCES public.dvr_series_rules (id) ON DELETE SET NULL,
    channel_id text NOT NULL,
    program_id text,
    status text NOT NULL DEFAULT 'scheduled',
    start_at timestamptz NOT NULL,
    stop_at timestamptz NOT NULL,
    title text NOT NULL DEFAULT '',
    -- Copied from the guide and the lineup when the recording is made.
    subtitle text NOT NULL DEFAULT '',
    description text NOT NULL DEFAULT '',
    season_number integer,
    episode_number integer,
    channel_number text NOT NULL DEFAULT '',
    channel_name text NOT NULL DEFAULT '',
    path text NOT NULL DEFAULT '',
    library_item_id text,
    last_error text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT dvr_recordings_time_check CHECK (stop_at > start_at),
    CONSTRAINT dvr_recordings_status_check CHECK (status IN ('scheduled', 'recording', 'completed', 'failed', 'cancelled'))
);

CREATE INDEX dvr_recordings_status_start_idx ON public.dvr_recordings (status, start_at);
CREATE INDEX dvr_recordings_owner_idx ON public.dvr_recordings (user_id, profile_id);

-- A rule records an airing once, even when a guide update gives it a new id.
CREATE UNIQUE INDEX dvr_recordings_rule_airing_idx
    ON public.dvr_recordings (series_rule_id, channel_id, start_at)
    WHERE series_rule_id IS NOT NULL AND status <> 'failed';

-- +goose Down
DROP TABLE IF EXISTS public.dvr_recordings;
DROP TABLE IF EXISTS public.dvr_series_rules;
