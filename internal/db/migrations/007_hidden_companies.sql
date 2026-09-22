-- +goose Up
ALTER TABLE vacancies ADD COLUMN company_key TEXT;
CREATE INDEX idx_vacancies_company_key ON vacancies (company_key);

CREATE TABLE hidden_companies (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    company_key TEXT NOT NULL,
    label TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, company_key)
);

-- +goose Down
DROP TABLE IF EXISTS hidden_companies;
DROP INDEX IF EXISTS idx_vacancies_company_key;
ALTER TABLE vacancies DROP COLUMN IF EXISTS company_key;
