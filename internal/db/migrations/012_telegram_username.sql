-- +goose Up
ALTER TABLE users ADD COLUMN telegram_username TEXT;
CREATE UNIQUE INDEX users_telegram_username_idx ON users (telegram_username) WHERE telegram_username IS NOT NULL;

-- +goose Down
DROP INDEX users_telegram_username_idx;
ALTER TABLE users DROP COLUMN telegram_username;
