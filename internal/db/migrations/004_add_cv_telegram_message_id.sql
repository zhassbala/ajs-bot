-- +goose Up
ALTER TABLE cvs ADD COLUMN telegram_message_id BIGINT;

-- +goose Down
ALTER TABLE cvs DROP COLUMN IF EXISTS telegram_message_id;
