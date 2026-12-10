-- +goose Up
ALTER TABLE llm_daily_budget DROP CONSTRAINT llm_daily_budget_total_attempts_check;
ALTER TABLE llm_daily_budget DROP CONSTRAINT llm_daily_budget_search_attempts_check;
ALTER TABLE llm_daily_budget
    ADD CONSTRAINT llm_daily_budget_total_attempts_check CHECK (total_attempts BETWEEN 0 AND 100);
ALTER TABLE llm_daily_budget
    ADD CONSTRAINT llm_daily_budget_search_attempts_check CHECK (search_attempts BETWEEN 0 AND 70);

-- +goose Down
ALTER TABLE llm_daily_budget DROP CONSTRAINT llm_daily_budget_total_attempts_check;
ALTER TABLE llm_daily_budget DROP CONSTRAINT llm_daily_budget_search_attempts_check;
ALTER TABLE llm_daily_budget
    ADD CONSTRAINT llm_daily_budget_total_attempts_check CHECK (total_attempts BETWEEN 0 AND 30);
ALTER TABLE llm_daily_budget
    ADD CONSTRAINT llm_daily_budget_search_attempts_check CHECK (search_attempts BETWEEN 0 AND 20);
