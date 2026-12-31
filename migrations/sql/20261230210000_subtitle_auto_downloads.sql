-- +goose Up
-- One row per file and language that automatic subtitle downloads have
-- searched for. It spaces out repeat searches for titles the providers don't
-- have, and claimed_until keeps two servers off the same file. A row whose
-- outcome is 'downloaded' is never searched again by itself, so a subtitle an
-- administrator deletes stays deleted.
CREATE TABLE public.subtitle_auto_downloads (
    media_file_id   integer NOT NULL REFERENCES public.media_files(id) ON DELETE CASCADE,
    language        text NOT NULL,
    outcome         text NOT NULL DEFAULT 'pending'
        CHECK (outcome IN ('pending', 'downloaded', 'not_found', 'failed')),
    misses          integer NOT NULL DEFAULT 0,
    last_attempt_at timestamp with time zone NOT NULL DEFAULT now(),
    next_attempt_at timestamp with time zone NOT NULL DEFAULT now(),
    claimed_until   timestamp with time zone,
    PRIMARY KEY (media_file_id, language)
);

-- +goose Down
DROP TABLE IF EXISTS public.subtitle_auto_downloads;
