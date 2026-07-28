-- +goose Up
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TYPE onboarding_step AS ENUM (
    'none',
    'await_first_name',
    'await_last_name',
    'await_cv',
    'done'
);

CREATE TYPE cv_status AS ENUM (
    'pending',
    'processing',
    'ready',
    'failed'
);

CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    telegram_id BIGINT NOT NULL UNIQUE,
    first_name TEXT NOT NULL DEFAULT '',
    last_name TEXT NOT NULL DEFAULT '',
    phone TEXT,
    linkedin_url TEXT,
    github_url TEXT,
    onboarding_step onboarding_step NOT NULL DEFAULT 'none',
    edit_field TEXT NOT NULL DEFAULT '',
    edit_cv_id UUID,
    context_edit TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_users_telegram_id ON users (telegram_id);

CREATE TABLE cvs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title TEXT NOT NULL DEFAULT '',
    storage_path TEXT NOT NULL,
    telegram_file_id TEXT,
    status cv_status NOT NULL DEFAULT 'pending',
    context JSONB,
    error_message TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_cvs_user_id ON cvs (user_id);

ALTER TABLE users
    ADD CONSTRAINT users_edit_cv_id_fkey
    FOREIGN KEY (edit_cv_id) REFERENCES cvs (id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_edit_cv_id_fkey;
DROP TABLE IF EXISTS cvs;
DROP TABLE IF EXISTS users;
DROP TYPE IF EXISTS cv_status;
DROP TYPE IF EXISTS onboarding_step;
