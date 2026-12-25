-- +goose Up
-- The firmware version a tuner offers to install, filled in by the next scan.
ALTER TABLE livetv_tuners
    ADD COLUMN firmware_update text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE livetv_tuners
    DROP COLUMN firmware_update;
