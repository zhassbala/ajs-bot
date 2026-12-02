-- +goose Up
CREATE TABLE search_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    status TEXT NOT NULL DEFAULT 'searching' CHECK (
        status IN ('searching', 'scoring', 'delivering', 'complete', 'partial')
    ),
    progress_chat_id BIGINT NOT NULL DEFAULT 0,
    progress_message_id INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),
    deadline_at TIMESTAMPTZ NOT NULL DEFAULT (statement_timestamp() + INTERVAL '15 minutes'),
    ready_at TIMESTAMPTZ,
    planned_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    fetched INTEGER NOT NULL DEFAULT 0,
    new_matches INTEGER NOT NULL DEFAULT 0,
    source_errors INTEGER NOT NULL DEFAULT 0,
    unfinished_matches INTEGER NOT NULL DEFAULT 0,
    partial BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE UNIQUE INDEX search_runs_one_active_per_user ON search_runs (user_id)
    WHERE finished_at IS NULL;

CREATE TABLE search_run_calls (
    run_id UUID NOT NULL REFERENCES search_runs (id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    query_key TEXT NOT NULL,
    fetched INTEGER NOT NULL,
    new_vacancies INTEGER NOT NULL,
    updated_vacancies INTEGER NOT NULL,
    failed BOOLEAN NOT NULL,
    PRIMARY KEY (run_id, source, query_key)
);

CREATE TABLE search_run_vacancies (
    run_id UUID NOT NULL REFERENCES search_runs (id) ON DELETE CASCADE,
    source TEXT NOT NULL,
    vacancy_id UUID NOT NULL REFERENCES vacancies (id) ON DELETE CASCADE,
    PRIMARY KEY (run_id, source, vacancy_id)
);

CREATE TABLE search_run_matches (
    run_id UUID NOT NULL REFERENCES search_runs (id) ON DELETE CASCADE,
    match_id UUID NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    minimum_score INTEGER NOT NULL DEFAULT 60 CHECK (minimum_score BETWEEN 0 AND 100),
    PRIMARY KEY (run_id, match_id)
);

CREATE TABLE search_run_scoring (
    run_id UUID NOT NULL REFERENCES search_runs (id) ON DELETE CASCADE,
    vacancy_id UUID NOT NULL REFERENCES vacancies (id) ON DELETE CASCADE,
    finished_at TIMESTAMPTZ,
    PRIMARY KEY (run_id, vacancy_id)
);

CREATE TABLE search_run_deliveries (
    run_id UUID NOT NULL REFERENCES search_runs (id) ON DELETE CASCADE,
    cluster_key TEXT NOT NULL,
    match_id UUID REFERENCES matches (id) ON DELETE SET NULL,
    position INTEGER NOT NULL,
    extra INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (
        status IN ('pending', 'sending', 'confirmed', 'failed', 'ambiguous', 'skipped')
    ),
    river_job_id BIGINT,
    river_attempt INTEGER,
    telegram_message_id INTEGER,
    telegram_error_code INTEGER,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (run_id, cluster_key),
    UNIQUE (run_id, position)
);

CREATE INDEX search_run_deliveries_outcomes ON search_run_deliveries (cluster_key, run_id)
    WHERE status IN ('confirmed', 'ambiguous');

CREATE TABLE search_run_delivery_attempts (
    run_id UUID NOT NULL,
    cluster_key TEXT NOT NULL,
    river_job_id BIGINT NOT NULL,
    river_attempt INTEGER NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('sending', 'confirmed', 'failed', 'ambiguous', 'skipped')),
    telegram_message_id INTEGER,
    telegram_error_code INTEGER,
    started_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    finished_at TIMESTAMPTZ,
    PRIMARY KEY (run_id, cluster_key, river_job_id, river_attempt),
    FOREIGN KEY (run_id, cluster_key) REFERENCES search_run_deliveries (run_id, cluster_key) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE search_run_delivery_attempts;
DROP TABLE search_run_deliveries;
DROP TABLE search_run_scoring;
DROP TABLE search_run_matches;
DROP TABLE search_run_vacancies;
DROP TABLE search_run_calls;
DROP TABLE search_runs;
