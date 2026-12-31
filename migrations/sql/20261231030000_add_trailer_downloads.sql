-- +goose Up
-- Trailers downloaded onto the server. Keyed by the hosting site's own id, not
-- by an item_videos row: a metadata refresh replaces those rows, and two titles
-- can name the same trailer. A backup has these rows but not the files.
CREATE TABLE public.trailer_downloads (
    site text NOT NULL,
    site_key text NOT NULL,
    status text NOT NULL,
    -- Relative to the trailer folder. Empty until a download succeeds.
    file_name text NOT NULL DEFAULT '',
    -- The id the trailer folder holds, so that a server seeing another folder
    -- does not take the file for deleted.
    folder_id text NOT NULL DEFAULT '',
    size_bytes bigint NOT NULL DEFAULT 0,
    -- Failed downloads in a row, which set how long the next one waits.
    attempts integer NOT NULL DEFAULT 0,
    last_error text NOT NULL DEFAULT '',
    next_attempt_at timestamptz,
    downloaded_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (site, site_key),
    CONSTRAINT trailer_downloads_status_check CHECK (status IN ('ready', 'failed')),
    CONSTRAINT trailer_downloads_ready_check CHECK (status <> 'ready' OR (file_name <> '' AND folder_id <> '' AND size_bytes > 0))
);

-- +goose Down
DROP TABLE IF EXISTS public.trailer_downloads;
