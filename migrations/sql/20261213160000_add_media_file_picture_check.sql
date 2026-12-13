-- +goose Up
-- The picture check samples a few frames of each video file and records what
-- it found against the file revision it read (size and mtime copied from the
-- row), so a replaced file is checked again. picture_issue is NULL for a
-- picture that looked right; otherwise it names the problem, such as
-- flat_chroma for a picture that plays as solid green or magenta, with a
-- human-readable detail. Nullable columns without defaults add no rewrite.
ALTER TABLE public.media_files
    ADD COLUMN IF NOT EXISTS picture_checked_at timestamptz,
    ADD COLUMN IF NOT EXISTS picture_check_size bigint,
    ADD COLUMN IF NOT EXISTS picture_check_modified_at timestamptz,
    ADD COLUMN IF NOT EXISTS picture_issue text,
    ADD COLUMN IF NOT EXISTS picture_issue_detail text;

-- +goose Down
ALTER TABLE public.media_files
    DROP COLUMN IF EXISTS picture_issue_detail,
    DROP COLUMN IF EXISTS picture_issue,
    DROP COLUMN IF EXISTS picture_check_modified_at,
    DROP COLUMN IF EXISTS picture_check_size,
    DROP COLUMN IF EXISTS picture_checked_at;
