-- +goose Up
CREATE TABLE llm_daily_budget (
    day DATE PRIMARY KEY,
    total_attempts INT NOT NULL CHECK (total_attempts BETWEEN 0 AND 30),
    search_attempts INT NOT NULL CHECK (search_attempts BETWEEN 0 AND 20)
);

CREATE TABLE llm_calls (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    day DATE NOT NULL REFERENCES llm_daily_budget (day),
    reserved_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    operation TEXT NOT NULL CHECK (operation IN ('cv', 'search', 'draft', 'shadow')),
    model TEXT NOT NULL,
    source TEXT,
    run_id UUID,
    pair_id UUID,
    finished_at TIMESTAMPTZ,
    outcome TEXT,
    latency_ms BIGINT,
    input_tokens BIGINT,
    cached_input_tokens BIGINT,
    output_tokens BIGINT,
    reasoning_output_tokens BIGINT,
    total_tokens BIGINT,
    cost_usd NUMERIC(18,10)
);
CREATE INDEX llm_calls_run_id ON llm_calls (run_id) WHERE run_id IS NOT NULL;

-- +goose Down
DROP TABLE llm_calls;
DROP TABLE llm_daily_budget;
