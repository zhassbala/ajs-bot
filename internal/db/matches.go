package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"cv-extractor/internal/models"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type MatchesRepo struct {
	pool *pgxpool.Pool
}

func NewMatchesRepo(pool *pgxpool.Pool) *MatchesRepo {
	return &MatchesRepo{pool: pool}
}

const matchColumns = `m.id, m.cv_id, m.vacancy_id, m.score, m.score_breakdown, m.form_answers, m.status, m.created_at`

// vacancyColumnsV mirrors vacancyColumns but qualified with the "v" alias for JOIN queries.
const vacancyColumnsV = `v.id, v.provider, v.external_id, v.url, v.company, v.company_key, v.title, v.description,
	v.location, v.workplace, v.employment_type, v.posted_at, v.fingerprint, v.raw, v.job_context,
	v.application_form, v.created_at, v.canonical_url, v.last_seen`

// clusterKeyExpr groups regional copies of the same role. A missing fingerprint
// stays its own group so untitled rows are not collapsed together.
const clusterKeyExpr = `COALESCE(NULLIF(v.fingerprint, ''), v.id::text)`

const notHiddenCompanySQL = `NOT EXISTS (
	SELECT 1 FROM hidden_companies h
	WHERE h.user_id = c.user_id
	  AND v.company_key <> ''
	  AND h.company_key = v.company_key
)`

const matchVacancyColumns = matchColumns + `, ` + vacancyColumnsV

func scanMatch(row pgx.Row) (*models.Match, error) {
	var m models.Match
	var status string
	var score *int
	err := row.Scan(
		&m.ID, &m.CVID, &m.VacancyID, &score, &m.ScoreBreakdown, &m.FormAnswers, &status, &m.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	m.Score = score
	m.Status = models.MatchStatus(status)
	return &m, nil
}

func scanMatchWithVacancy(row pgx.Row) (*models.MatchWithVacancy, error) {
	var mv models.MatchWithVacancy
	var status string
	var score *int
	err := row.Scan(
		&mv.ID, &mv.CVID, &mv.VacancyID, &score, &mv.ScoreBreakdown, &mv.FormAnswers, &status, &mv.CreatedAt,
		&mv.Vacancy.ID, &mv.Vacancy.Provider, &mv.Vacancy.ExternalID, &mv.Vacancy.URL, &mv.Vacancy.Company,
		&mv.Vacancy.CompanyKey, &mv.Vacancy.Title, &mv.Vacancy.Description, &mv.Vacancy.Location, &mv.Vacancy.Workplace,
		&mv.Vacancy.EmploymentType, &mv.Vacancy.PostedAt, &mv.Vacancy.Fingerprint, &mv.Vacancy.Raw,
		&mv.Vacancy.JobContext, &mv.Vacancy.ApplicationForm, &mv.Vacancy.CreatedAt,
		&mv.Vacancy.CanonicalURL, &mv.Vacancy.LastSeen,
	)
	if err != nil {
		return nil, err
	}
	mv.Score = score
	mv.Status = models.MatchStatus(status)
	return &mv, nil
}

// CreateBatch inserts matches for a CV against multiple vacancies, ignoring conflicts.
func (r *MatchesRepo) CreateBatch(ctx context.Context, cvID uuid.UUID, vacancyIDs []uuid.UUID) (int64, error) {
	if len(vacancyIDs) == 0 {
		return 0, nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin matches tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var n int64
	for _, vid := range vacancyIDs {
		tag, err := tx.Exec(ctx, `
			INSERT INTO matches (cv_id, vacancy_id, status)
			VALUES ($1, $2, 'new')
			ON CONFLICT (cv_id, vacancy_id) DO NOTHING`, cvID, vid)
		if err != nil {
			return 0, fmt.Errorf("insert match: %w", err)
		}
		n += tag.RowsAffected()
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit matches tx: %w", err)
	}
	return n, nil
}

func (r *MatchesRepo) SetScore(ctx context.Context, id uuid.UUID, score int, breakdown json.RawMessage) error {
	// Only leave 'new'. A dismiss or exclude that landed while scoring was in
	// flight must not be overwritten back to scored.
	_, err := r.pool.Exec(ctx, `
		UPDATE matches SET score = $2, score_breakdown = $3, status = 'scored'
		WHERE id = $1 AND status = 'new'`, id, score, breakdown)
	if err != nil {
		return fmt.Errorf("set score: %w", err)
	}
	return nil
}

func (r *MatchesRepo) SetStatus(ctx context.Context, id uuid.UUID, status models.MatchStatus) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE matches SET status = $2 WHERE id = $1`, id, string(status))
	if err != nil {
		return fmt.Errorf("set status: %w", err)
	}
	return nil
}

func (r *MatchesRepo) SetExcluded(ctx context.Context, id uuid.UUID, breakdown json.RawMessage) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE matches SET status = 'excluded', score_breakdown = $2 WHERE id = $1 AND status = 'new'`, id, breakdown)
	if err != nil {
		return fmt.Errorf("set excluded: %w", err)
	}
	return nil
}

func (r *MatchesRepo) SetFormAnswers(ctx context.Context, id uuid.UUID, answers json.RawMessage) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE matches SET form_answers = $2 WHERE id = $1`, id, answers)
	if err != nil {
		return fmt.Errorf("set form answers: %w", err)
	}
	return nil
}

// CountClusters returns how many distinct roles have a match in statuses.
func (r *MatchesRepo) CountClusters(ctx context.Context, userID uuid.UUID, statuses []string) (int, error) {
	if len(statuses) == 0 {
		return 0, nil
	}
	var count int
	err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM (
			SELECT `+clusterKeyExpr+` AS grp
			FROM matches m
			JOIN vacancies v ON v.id = m.vacancy_id
			JOIN cvs c ON c.id = m.cv_id
			WHERE c.user_id = $1
			  AND m.status = ANY($2)
			  AND `+notHiddenCompanySQL+`
			GROUP BY 1
		) groups`, userID, statuses).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count clusters: %w", err)
	}
	return count, nil
}

// ListClusterKeys pages distinct role fingerprints in statuses, best score first.
func (r *MatchesRepo) ListClusterKeys(ctx context.Context, userID uuid.UUID, statuses []string, offset, limit int) ([]string, error) {
	if len(statuses) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 10
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+clusterKeyExpr+` AS grp
		FROM matches m
		JOIN vacancies v ON v.id = m.vacancy_id
		JOIN cvs c ON c.id = m.cv_id
		WHERE c.user_id = $1
		  AND m.status = ANY($2)
		  AND `+notHiddenCompanySQL+`
		GROUP BY 1
		ORDER BY MAX(m.score) DESC NULLS LAST, MAX(m.created_at) DESC
		LIMIT $3 OFFSET $4`, userID, statuses, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list cluster keys: %w", err)
	}
	defer rows.Close()
	return scanClusterKeys(rows)
}

// ListDeliveryClusterKeys returns the top distinct unsent roles above minScore.
func (r *MatchesRepo) ListDeliveryClusterKeys(ctx context.Context, userID uuid.UUID, minScore, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 7
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+clusterKeyExpr+` AS grp
		FROM matches m
		JOIN vacancies v ON v.id = m.vacancy_id
		JOIN cvs c ON c.id = m.cv_id
		WHERE c.user_id = $1
		  AND m.status = 'scored'
		  AND m.score >= $2
		  AND `+notHiddenCompanySQL+`
		GROUP BY 1
		ORDER BY MAX(m.score) DESC NULLS LAST, MAX(m.created_at) DESC
		LIMIT $3`, userID, minScore, limit)
	if err != nil {
		return nil, fmt.Errorf("list delivery cluster keys: %w", err)
	}
	defer rows.Close()
	return scanClusterKeys(rows)
}

// ListClusterMatches loads every match in the given role groups for a user.
func (r *MatchesRepo) ListClusterMatches(ctx context.Context, userID uuid.UUID, keys, statuses []string) ([]models.MatchWithVacancy, error) {
	if len(keys) == 0 || len(statuses) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+matchVacancyColumns+`
		FROM matches m
		JOIN vacancies v ON v.id = m.vacancy_id
		JOIN cvs c ON c.id = m.cv_id
		WHERE c.user_id = $1
		  AND `+clusterKeyExpr+` = ANY($2)
		  AND m.status = ANY($3)
		  AND `+notHiddenCompanySQL+`
		ORDER BY m.score DESC NULLS LAST, m.created_at DESC`, userID, keys, statuses)
	if err != nil {
		return nil, fmt.Errorf("list cluster matches: %w", err)
	}
	defer rows.Close()

	var out []models.MatchWithVacancy
	for rows.Next() {
		mv, err := scanMatchWithVacancy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *mv)
	}
	return out, rows.Err()
}

// SetClusterStatus updates every match in a role group whose status is in from.
func (r *MatchesRepo) SetClusterStatus(ctx context.Context, userID uuid.UUID, groupKey string, status models.MatchStatus, from []string) error {
	return r.SetClusterStatusWithAction(ctx, userID, groupKey, status, from, uuid.Nil, "")
}

// SetClusterStatusWithAction records a user's Save, Unsave or Skip atomically with the change.
func (r *MatchesRepo) SetClusterStatusWithAction(ctx context.Context, userID uuid.UUID, groupKey string, status models.MatchStatus, from []string, selectedID uuid.UUID, action string) error {
	if strings.TrimSpace(groupKey) == "" || len(from) == 0 {
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		WITH changed AS (
			UPDATE matches m
			SET status = $3
			FROM vacancies v, cvs c
			WHERE m.vacancy_id = v.id AND m.cv_id = c.id AND c.user_id = $1
				AND `+clusterKeyExpr+` = $2 AND m.status = ANY($4) AND m.status <> $3
			RETURNING m.id, m.vacancy_id
		)
		INSERT INTO vacancy_actions (match_id, vacancy_id, cluster_key, action)
		SELECT id, vacancy_id, $2, $6 FROM changed WHERE id = $5 AND $6 <> ''`,
		userID, groupKey, string(status), from, selectedID, action)
	if err != nil {
		return fmt.Errorf("set cluster status: %w", err)
	}
	return nil
}

// DismissByCompanyKey dismisses open matches from a company. Saved matches stay saved.
func (r *MatchesRepo) DismissByCompanyKey(ctx context.Context, userID uuid.UUID, companyKey string) error {
	if strings.TrimSpace(companyKey) == "" {
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE matches m
		SET status = 'dismissed'
		FROM vacancies v, cvs c
		WHERE m.vacancy_id = v.id
		  AND m.cv_id = c.id
		  AND c.user_id = $1
		  AND v.company_key = $2
		  AND m.status IN ('new', 'scored', 'sent')`, userID, companyKey)
	if err != nil {
		return fmt.Errorf("dismiss by company: %w", err)
	}
	return nil
}

func scanClusterKeys(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]string, error) {
	var out []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("scan cluster key: %w", err)
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

// ListNewByVacancy returns all matches with status 'new' for a given vacancy.
func (r *MatchesRepo) ListNewByVacancy(ctx context.Context, vacancyID uuid.UUID) ([]models.Match, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, cv_id, vacancy_id, score, score_breakdown, form_answers, status, created_at
		FROM matches WHERE vacancy_id = $1 AND status = 'new'`, vacancyID)
	if err != nil {
		return nil, fmt.Errorf("list new by vacancy: %w", err)
	}
	defer rows.Close()

	var out []models.Match
	for rows.Next() {
		m, err := scanMatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

// CountPendingScoring counts new matches for a user (not yet scored).
func (r *MatchesRepo) CountPendingScoring(ctx context.Context, userID uuid.UUID) (int64, error) {
	var n int64
	err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM matches m
		JOIN cvs c ON c.id = m.cv_id
		WHERE c.user_id = $1 AND m.status = 'new'`, userID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count pending scoring: %w", err)
	}
	return n, nil
}

func (r *MatchesRepo) GetByID(ctx context.Context, id uuid.UUID) (*models.Match, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT id, cv_id, vacancy_id, score, score_breakdown, form_answers, status, created_at
		FROM matches WHERE id = $1`, id)
	m, err := scanMatch(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get match: %w", err)
	}
	return m, nil
}

// GetOwnedWithVacancy scopes a match to its CV owner before returning it.
func (r *MatchesRepo) GetOwnedWithVacancy(ctx context.Context, userID, id uuid.UUID) (*models.MatchWithVacancy, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT `+matchVacancyColumns+`
		FROM matches m
		JOIN vacancies v ON v.id = m.vacancy_id
		JOIN cvs c ON c.id = m.cv_id
		WHERE m.id = $1 AND c.user_id = $2`, id, userID)
	return loadMatchWithVacancy(row)
}

func (r *MatchesRepo) GetByIDWithVacancy(ctx context.Context, id uuid.UUID) (*models.MatchWithVacancy, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT `+matchVacancyColumns+`
		FROM matches m
		JOIN vacancies v ON v.id = m.vacancy_id
		WHERE m.id = $1`, id)
	return loadMatchWithVacancy(row)
}

func loadMatchWithVacancy(row pgx.Row) (*models.MatchWithVacancy, error) {
	mv, err := scanMatchWithVacancy(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get match with vacancy: %w", err)
	}
	return mv, nil
}
