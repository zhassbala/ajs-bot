package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"cv-extractor/internal/models"
	"cv-extractor/internal/providers"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type VacanciesRepo struct {
	pool *pgxpool.Pool
}

func NewVacanciesRepo(pool *pgxpool.Pool) *VacanciesRepo {
	return &VacanciesRepo{pool: pool}
}

const vacancyColumns = `id, provider, external_id, url, company, company_key, title, description,
	location, workplace, employment_type, posted_at, fingerprint, raw, job_context,
	application_form, created_at, canonical_url, last_seen`

func scanVacancy(row pgx.Row) (*models.Vacancy, error) {
	var v models.Vacancy
	err := row.Scan(
		&v.ID, &v.Provider, &v.ExternalID, &v.URL, &v.Company, &v.CompanyKey, &v.Title, &v.Description,
		&v.Location, &v.Workplace, &v.EmploymentType, &v.PostedAt, &v.Fingerprint, &v.Raw,
		&v.JobContext, &v.ApplicationForm, &v.CreatedAt, &v.CanonicalURL, &v.LastSeen,
	)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// UpsertBatch inserts or ignores vacancies and returns the IDs of rows that were inserted.
func (r *VacanciesRepo) UpsertBatch(ctx context.Context, provider string, vacs []providers.RawVacancy) ([]uuid.UUID, error) {
	if len(vacs) == 0 {
		return nil, nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin upsert tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var inserted []uuid.UUID
	for _, rv := range vacs {
		raw := rv.Raw
		if len(raw) == 0 {
			raw = []byte("{}")
		}

		company := ""
		if rv.Company != nil {
			company = *rv.Company
		}
		var id uuid.UUID
		err := tx.QueryRow(ctx, `
			INSERT INTO vacancies (provider, external_id, url, company, company_key, title, description,
				location, workplace, employment_type, posted_at, fingerprint, raw)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			ON CONFLICT (provider, external_id) DO NOTHING
			RETURNING id`,
			provider, rv.ExternalID, rv.URL, rv.Company, providers.CompanyKey(company), rv.Title, rv.Description,
			rv.Location, rv.Workplace, rv.EmploymentType, rv.PostedAt, rv.Fingerprint, raw,
		).Scan(&id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return nil, fmt.Errorf("upsert vacancy: %w", err)
		}
		inserted = append(inserted, id)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit upsert tx: %w", err)
	}
	return inserted, nil
}

func (r *VacanciesRepo) GetByID(ctx context.Context, id uuid.UUID) (*models.Vacancy, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+vacancyColumns+` FROM vacancies WHERE id = $1`, id)
	v, err := scanVacancy(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get vacancy: %w", err)
	}
	return v, nil
}

func (r *VacanciesRepo) SetJobContext(ctx context.Context, id uuid.UUID, ctxJSON json.RawMessage) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE vacancies SET job_context = $2 WHERE id = $1`, id, ctxJSON)
	if err != nil {
		return fmt.Errorf("set job_context: %w", err)
	}
	return nil
}

// SetJobContextIfCurrent avoids caching an extraction against changed vacancy facts.
func (r *VacanciesRepo) SetJobContextIfCurrent(ctx context.Context, current models.Vacancy, contextJSON json.RawMessage) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE vacancies SET job_context = $2 WHERE id = $1
			AND description IS NOT DISTINCT FROM $3 AND title IS NOT DISTINCT FROM $4
			AND company IS NOT DISTINCT FROM $5 AND location IS NOT DISTINCT FROM $6
			AND workplace IS NOT DISTINCT FROM $7 AND employment_type IS NOT DISTINCT FROM $8`,
		current.ID, contextJSON, current.Description, current.Title, current.Company, current.Location,
		current.Workplace, current.EmploymentType)
	if err != nil {
		return fmt.Errorf("set job context: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("vacancy content changed during extraction")
	}
	return nil
}

func (r *VacanciesRepo) SetApplicationForm(ctx context.Context, id uuid.UUID, formJSON json.RawMessage) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE vacancies SET application_form = $2 WHERE id = $1`, id, formJSON)
	if err != nil {
		return fmt.Errorf("set application_form: %w", err)
	}
	return nil
}

func (r *VacanciesRepo) GetApplicationForm(ctx context.Context, id uuid.UUID) (json.RawMessage, error) {
	var form json.RawMessage
	err := r.pool.QueryRow(ctx, `
		SELECT application_form FROM vacancies WHERE id = $1`, id).Scan(&form)
	if err != nil {
		return nil, fmt.Errorf("get application_form: %w", err)
	}
	return form, nil
}

// ListUnextractedByIDs returns vacancies whose job_context is missing among the given IDs.
func (r *VacanciesRepo) ListUnextractedByIDs(ctx context.Context, ids []uuid.UUID) ([]models.Vacancy, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+vacancyColumns+` FROM vacancies
		WHERE id = ANY($1) AND job_context IS NULL`, ids)
	if err != nil {
		return nil, fmt.Errorf("list unextracted: %w", err)
	}
	defer rows.Close()

	var out []models.Vacancy
	for rows.Next() {
		v, err := scanVacancy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

// ListByProviderExternalIDs returns a map of external_id -> id for matching provider/IDs.
func (r *VacanciesRepo) ListByProviderExternalIDs(ctx context.Context, provider string, externalIDs []string) (map[string]uuid.UUID, error) {
	if len(externalIDs) == 0 {
		return map[string]uuid.UUID{}, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, external_id FROM vacancies
		WHERE provider = $1 AND external_id = ANY($2)`, provider, externalIDs)
	if err != nil {
		return nil, fmt.Errorf("list by external ids: %w", err)
	}
	defer rows.Close()

	out := make(map[string]uuid.UUID, len(externalIDs))
	for rows.Next() {
		var id uuid.UUID
		var ext string
		if err := rows.Scan(&id, &ext); err != nil {
			return nil, err
		}
		out[strings.TrimSpace(ext)] = id
	}
	return out, rows.Err()
}

// BackfillCompanyKeys sets company_key on vacancies inserted before the column
// existed. Empty companies are stored as an empty key so they are not selected again.
func (r *VacanciesRepo) BackfillCompanyKeys(ctx context.Context) error {
	for {
		rows, err := r.pool.Query(ctx, `
			SELECT id, company FROM vacancies
			WHERE company_key IS NULL
			LIMIT 200`)
		if err != nil {
			return fmt.Errorf("backfill company keys: %w", err)
		}

		type pending struct {
			id      uuid.UUID
			company *string
		}
		var batch []pending
		for rows.Next() {
			var item pending
			if err := rows.Scan(&item.id, &item.company); err != nil {
				rows.Close()
				return fmt.Errorf("scan company key backfill: %w", err)
			}
			batch = append(batch, item)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("backfill company keys: %w", err)
		}
		rows.Close()
		if len(batch) == 0 {
			return nil
		}

		for _, item := range batch {
			company := ""
			if item.company != nil {
				company = *item.company
			}
			if _, err := r.pool.Exec(ctx, `
				UPDATE vacancies SET company_key = $2
				WHERE id = $1 AND company_key IS NULL`, item.id, providers.CompanyKey(company)); err != nil {
				return fmt.Errorf("backfill company key: %w", err)
			}
		}
	}
}
