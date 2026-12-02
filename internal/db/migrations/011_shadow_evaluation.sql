-- +goose Up
CREATE TABLE search_run_prefiltered (
    run_id UUID NOT NULL REFERENCES search_runs (id) ON DELETE CASCADE,
    cv_id UUID NOT NULL REFERENCES cvs (id) ON DELETE CASCADE,
    vacancy_id UUID NOT NULL REFERENCES vacancies (id) ON DELETE CASCADE,
    minimum_score INTEGER NOT NULL,
    PRIMARY KEY (run_id, cv_id, vacancy_id)
);

CREATE TABLE match_eval_cache (
    cache_key TEXT PRIMARY KEY,
    score INTEGER NOT NULL CHECK (score BETWEEN 0 AND 100),
    required_unknown BOOLEAN NOT NULL,
    geography TEXT NOT NULL,
    work_authorization TEXT NOT NULL,
    evidence JSONB NOT NULL
);

CREATE TABLE match_evaluations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id UUID NOT NULL REFERENCES search_runs (id) ON DELETE CASCADE,
    cv_id UUID NOT NULL REFERENCES cvs (id) ON DELETE CASCADE,
    vacancy_id UUID NOT NULL REFERENCES vacancies (id) ON DELETE CASCADE,
    match_id UUID REFERENCES matches (id) ON DELETE SET NULL,
    source TEXT NOT NULL,
    sample TEXT NOT NULL CHECK (sample IN ('strong', 'borderline', 'weak')),
    minimum_score INTEGER NOT NULL,
    go_score INTEGER,
    go_decision TEXT NOT NULL CHECK (go_decision IN ('eligible', 'below_threshold', 'excluded', 'prefiltered')),
    model TEXT NOT NULL,
    rubric_version TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'complete', 'cache_hit', 'budget_skipped', 'failed', 'no_requirements')),
    cache_key TEXT REFERENCES match_eval_cache (cache_key),
    divergence TEXT[] NOT NULL DEFAULT '{}',
    manual_label TEXT CHECK (manual_label IN ('fit', 'borderline', 'not_fit')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (run_id, sample),
    UNIQUE (run_id, cv_id, vacancy_id)
);

CREATE TABLE vacancy_actions (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    match_id UUID REFERENCES matches (id) ON DELETE SET NULL,
    vacancy_id UUID REFERENCES vacancies (id) ON DELETE CASCADE,
    cluster_key TEXT NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('save', 'unsave', 'skip')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX vacancy_actions_vacancy_id ON vacancy_actions (vacancy_id, created_at);
CREATE INDEX match_evaluations_created_at ON match_evaluations (created_at);

-- +goose Down
DROP TABLE vacancy_actions;
DROP TABLE match_evaluations;
DROP TABLE match_eval_cache;
DROP TABLE search_run_prefiltered;
