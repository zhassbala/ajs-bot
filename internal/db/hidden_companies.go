package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type HiddenCompany struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	CompanyKey string
	Label      string
	CreatedAt  time.Time
}

type HiddenCompaniesRepo struct {
	pool *pgxpool.Pool
}

func NewHiddenCompaniesRepo(pool *pgxpool.Pool) *HiddenCompaniesRepo {
	return &HiddenCompaniesRepo{pool: pool}
}

func (r *HiddenCompaniesRepo) Hide(ctx context.Context, userID uuid.UUID, companyKey, label string) error {
	companyKey = strings.TrimSpace(companyKey)
	label = strings.TrimSpace(label)
	if companyKey == "" || label == "" {
		return fmt.Errorf("hide company: empty company")
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO hidden_companies (user_id, company_key, label)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, company_key) DO UPDATE SET label = EXCLUDED.label`,
		userID, companyKey, label)
	if err != nil {
		return fmt.Errorf("hide company: %w", err)
	}
	return nil
}

func (r *HiddenCompaniesRepo) Unhide(ctx context.Context, userID, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		DELETE FROM hidden_companies WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("unhide company: %w", err)
	}
	return nil
}

func (r *HiddenCompaniesRepo) ListByUser(ctx context.Context, userID uuid.UUID) ([]HiddenCompany, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, company_key, label, created_at
		FROM hidden_companies
		WHERE user_id = $1
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list hidden companies: %w", err)
	}
	defer rows.Close()

	var out []HiddenCompany
	for rows.Next() {
		var h HiddenCompany
		if err := rows.Scan(&h.ID, &h.UserID, &h.CompanyKey, &h.Label, &h.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan hidden company: %w", err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (r *HiddenCompaniesRepo) KeysByUser(ctx context.Context, userID uuid.UUID) (map[string]struct{}, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT company_key FROM hidden_companies WHERE user_id = $1`, userID)
	if err != nil {
		return nil, fmt.Errorf("list hidden company keys: %w", err)
	}
	defer rows.Close()

	out := make(map[string]struct{})
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("scan hidden company key: %w", err)
		}
		if key != "" {
			out[key] = struct{}{}
		}
	}
	return out, rows.Err()
}
