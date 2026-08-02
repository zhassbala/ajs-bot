-- +goose Up
ALTER TABLE cvs ADD COLUMN is_active BOOLEAN NOT NULL DEFAULT TRUE;

CREATE TABLE vacancies (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    provider TEXT NOT NULL,
    external_id TEXT NOT NULL,
    url TEXT,
    company TEXT,
    title TEXT,
    description TEXT,
    location TEXT,
    workplace TEXT,
    employment_type TEXT,
    posted_at TIMESTAMPTZ,
    fingerprint TEXT,
    raw JSONB,
    job_context JSONB,
    application_form JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider, external_id)
);

CREATE INDEX idx_vacancies_fingerprint ON vacancies (fingerprint);

CREATE TABLE matches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    cv_id UUID NOT NULL REFERENCES cvs (id) ON DELETE CASCADE,
    vacancy_id UUID NOT NULL REFERENCES vacancies (id) ON DELETE CASCADE,
    score INT,
    score_breakdown JSONB,
    form_answers JSONB,
    status TEXT NOT NULL DEFAULT 'new',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (cv_id, vacancy_id)
);

CREATE INDEX idx_matches_cv_id ON matches (cv_id);
CREATE INDEX idx_matches_vacancy_id ON matches (vacancy_id);
CREATE INDEX idx_matches_status ON matches (status);

-- +goose Down
DROP TABLE IF EXISTS matches;
DROP TABLE IF EXISTS vacancies;
ALTER TABLE cvs DROP COLUMN IF EXISTS is_active;
