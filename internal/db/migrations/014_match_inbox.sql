-- +goose Up
CREATE INDEX matches_cv_status ON matches (cv_id, status, score DESC NULLS LAST, created_at DESC)
    INCLUDE (vacancy_id);

CREATE INDEX matches_vacancy_open ON matches (vacancy_id)
    WHERE status IN ('new', 'scored', 'excluded');

CREATE INDEX search_runs_finished ON search_runs (finished_at)
    WHERE finished_at IS NOT NULL;

DROP INDEX idx_matches_status;
DROP INDEX idx_matches_cv_id;
DROP INDEX idx_vacancies_fingerprint;

-- +goose Down
CREATE INDEX idx_vacancies_fingerprint ON vacancies (fingerprint);
CREATE INDEX idx_matches_cv_id ON matches (cv_id);
CREATE INDEX idx_matches_status ON matches (status);

DROP INDEX search_runs_finished;
DROP INDEX matches_vacancy_open;
DROP INDEX matches_cv_status;
