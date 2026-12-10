package db

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"cv-extractor/internal/providers"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type VacancyImport struct {
	IDs     map[string]uuid.UUID
	New     int
	Updated int
}

func (r *VacanciesRepo) ImportBatch(ctx context.Context, source string, vacancies []providers.RawVacancy) (VacancyImport, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return VacancyImport{}, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	result, err := r.ImportBatchTx(ctx, tx, source, vacancies)
	if err != nil {
		return VacancyImport{}, err
	}
	return result, tx.Commit(ctx)
}

// ImportBatchTx records provider observations and returns stable IDs the caller
// can associate with its search and queue for scoring in the same transaction.
func (r *VacanciesRepo) ImportBatchTx(ctx context.Context, tx pgx.Tx, source string, vacancies []providers.RawVacancy) (VacancyImport, error) {
	source = providers.NormalizeSource(source)
	if source == "" {
		return VacancyImport{}, fmt.Errorf("vacancy source is required")
	}
	result := VacancyImport{IDs: make(map[string]uuid.UUID, len(vacancies))}
	if len(vacancies) == 0 {
		return result, nil
	}

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('vacancy-import:' || $1, 0))`, source); err != nil {
		return VacancyImport{}, err
	}
	seen := make(map[uuid.UUID]struct{})
	for _, raw := range vacancies {
		v := providers.NormalizeVacancy(source, raw)
		if v.ExternalID == "" || result.IDs[v.ExternalID] != uuid.Nil {
			continue
		}
		id, inserted, updated, err := importVacancy(ctx, tx, v)
		if err != nil {
			return VacancyImport{}, fmt.Errorf("import %s vacancy: %w", source, err)
		}
		result.IDs[v.ExternalID] = id
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		if inserted {
			result.New++
		}
		if updated {
			result.Updated++
		}
	}
	return result, nil
}

func importVacancy(ctx context.Context, tx pgx.Tx, v providers.RawVacancy) (id uuid.UUID, inserted, updated bool, err error) {
	existing, err := scanVacancy(tx.QueryRow(ctx, `
		SELECT `+vacancyColumns+` FROM vacancies
		WHERE provider = $1 AND (external_id = $2 OR ($3::text IS NOT NULL AND (canonical_url = $3 OR url = $3)))
		ORDER BY (external_id = $2) DESC, created_at, id LIMIT 1
		FOR UPDATE
	`, v.Source, v.ExternalID, v.CanonicalURL))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, false, err
	}

	companyKey := ""
	if v.Company != nil {
		companyKey = providers.CompanyKey(*v.Company)
	}
	if existing == nil {
		err = tx.QueryRow(ctx, `
			INSERT INTO vacancies (provider, external_id, url, canonical_url, company, company_key, title, description,
				location, workplace, employment_type, posted_at, fingerprint, raw)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING id
		`, v.Source, v.ExternalID, v.URL, v.CanonicalURL, v.Company, companyKey, v.Title, v.Description,
			v.Location, v.Workplace, v.EmploymentType, v.PostedAt, v.Fingerprint, v.Raw).Scan(&id)
		return id, err == nil, false, err
	}

	plainChanged := !reflect.DeepEqual(existing.Description, v.Description)
	rawSame, rawOK := providers.RawPostingSame(existing.Raw, v.Raw)
	sourceChanged := plainChanged
	if rawOK {
		sourceChanged = !rawSame
	}
	contextChanged := !reflect.DeepEqual(existing.Title, v.Title) ||
		!reflect.DeepEqual(existing.Company, v.Company) || sourceChanged ||
		!reflect.DeepEqual(existing.Location, v.Location) || !reflect.DeepEqual(existing.Workplace, v.Workplace) ||
		!reflect.DeepEqual(existing.EmploymentType, v.EmploymentType)
	dateChanged := (existing.PostedAt == nil) != (v.PostedAt == nil) ||
		existing.PostedAt != nil && v.PostedAt != nil && !existing.PostedAt.Equal(*v.PostedAt)
	updated = contextChanged || plainChanged || dateChanged || !reflect.DeepEqual(existing.URL, v.URL) ||
		!reflect.DeepEqual(existing.CanonicalURL, v.CanonicalURL) || !reflect.DeepEqual(existing.Fingerprint, &v.Fingerprint)
	_, err = tx.Exec(ctx, `
		UPDATE vacancies SET url = $2, canonical_url = $3, company = $4, company_key = $5, title = $6,
			description = $7, location = $8, workplace = $9, employment_type = $10, posted_at = $11,
			fingerprint = $12, raw = $13, last_seen = clock_timestamp(),
			job_context = CASE WHEN $14 THEN NULL ELSE job_context END,
			application_form = CASE WHEN $14 THEN NULL ELSE application_form END
		WHERE id = $1
	`, existing.ID, v.URL, v.CanonicalURL, v.Company, companyKey, v.Title, v.Description, v.Location,
		v.Workplace, v.EmploymentType, v.PostedAt, v.Fingerprint, v.Raw, contextChanged)
	if err == nil && contextChanged {
		_, err = tx.Exec(ctx, `
			UPDATE matches SET score = NULL, score_breakdown = NULL, status = 'new'
			WHERE vacancy_id = $1 AND status IN ('scored', 'excluded')
		`, existing.ID)
	}
	return existing.ID, false, updated, err
}
