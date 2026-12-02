-- +goose Up
ALTER TABLE vacancies
    ADD COLUMN canonical_url TEXT,
    ADD COLUMN last_seen TIMESTAMPTZ;
UPDATE vacancies SET last_seen = created_at;
ALTER TABLE vacancies
    ALTER COLUMN last_seen SET NOT NULL,
    ALTER COLUMN last_seen SET DEFAULT NOW();
CREATE INDEX vacancies_source_canonical_idx ON vacancies (provider, canonical_url) WHERE canonical_url IS NOT NULL;

-- +goose Down
DROP INDEX vacancies_source_canonical_idx;
ALTER TABLE vacancies DROP COLUMN last_seen, DROP COLUMN canonical_url;
