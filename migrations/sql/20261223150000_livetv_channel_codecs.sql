-- +goose Up
-- Filled in by the next channel scan. Until then blank codecs are treated as
-- ATSC 1.0 (MPEG-2 video, AC-3 audio), which is what Prairie assumed before.
ALTER TABLE livetv_channels
    ADD COLUMN video_codec text NOT NULL DEFAULT '',
    ADD COLUMN audio_codec text NOT NULL DEFAULT '',
    ADD COLUMN encrypted boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE livetv_channels
    DROP COLUMN encrypted,
    DROP COLUMN audio_codec,
    DROP COLUMN video_codec;
