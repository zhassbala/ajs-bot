-- +goose Up
ALTER TABLE cvs ADD COLUMN plain_text TEXT;

-- +goose Down
ALTER TABLE cvs DROP COLUMN IF EXISTS plain_text;
