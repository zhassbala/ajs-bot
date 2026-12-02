package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"cv-extractor/internal/models"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type UsersRepo struct {
	pool *pgxpool.Pool
}

func NewUsersRepo(pool *pgxpool.Pool) *UsersRepo {
	return &UsersRepo{pool: pool}
}

const userColumns = `id, telegram_id, COALESCE(telegram_username, ''), first_name, last_name, email, phone, linkedin_url, github_url,
	onboarding_step::text, edit_field, edit_cv_id, context_edit, preferences, created_at, updated_at`

func scanUser(row pgx.Row) (*models.User, error) {
	var u models.User
	var step string
	err := row.Scan(
		&u.ID, &u.TelegramID, &u.TelegramUsername, &u.FirstName, &u.LastName,
		&u.Email, &u.Phone, &u.LinkedInURL, &u.GitHubURL,
		&step, &u.EditField, &u.EditCVID, &u.ContextEdit, &u.Preferences,
		&u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	u.OnboardingStep = models.OnboardingStep(step)
	return &u, nil
}

func (r *UsersRepo) UpsertByTelegramID(ctx context.Context, telegramID int64, username string) (*models.User, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO users (telegram_id, telegram_username, onboarding_step)
		VALUES ($1, NULLIF($2, ''), 'await_first_name')
		ON CONFLICT (telegram_id) DO UPDATE SET
			telegram_username = COALESCE(NULLIF(EXCLUDED.telegram_username, ''), users.telegram_username),
			updated_at = NOW()
		RETURNING `+userColumns,
		telegramID, username,
	)
	u, err := scanUser(row)
	if err != nil {
		return nil, fmt.Errorf("upsert user: %w", err)
	}
	return u, nil
}

func (r *UsersRepo) RememberTelegramUsername(ctx context.Context, telegramID int64, username string) error {
	if username == "" {
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET telegram_username = $2, updated_at = NOW()
		WHERE telegram_id = $1 AND telegram_username IS DISTINCT FROM $2`, telegramID, username)
	return err
}

func (r *UsersRepo) GetByTelegramID(ctx context.Context, telegramID int64) (*models.User, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE telegram_id = $1`, telegramID)
	u, err := scanUser(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	return u, nil
}

func (r *UsersRepo) GetByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id)
	u, err := scanUser(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get user by id: %w", err)
	}
	return u, nil
}

func (r *UsersRepo) SetOnboardingStep(ctx context.Context, id uuid.UUID, step models.OnboardingStep) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET onboarding_step = $2, updated_at = NOW() WHERE id = $1`,
		id, step,
	)
	return err
}

func (r *UsersRepo) SetFirstName(ctx context.Context, id uuid.UUID, name string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET first_name = $2, onboarding_step = 'await_last_name', updated_at = NOW()
		WHERE id = $1`, id, name)
	return err
}

func (r *UsersRepo) SetLastName(ctx context.Context, id uuid.UUID, name string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET last_name = $2, onboarding_step = 'await_cv', updated_at = NOW()
		WHERE id = $1`, id, name)
	return err
}

func (r *UsersRepo) CompleteOnboarding(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET onboarding_step = 'done', edit_field = '', updated_at = NOW()
		WHERE id = $1`, id)
	return err
}

func (r *UsersRepo) SetPhone(ctx context.Context, id uuid.UUID, phone string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET phone = $2, edit_field = '', updated_at = NOW() WHERE id = $1`, id, phone)
	return err
}

func (r *UsersRepo) SetEmail(ctx context.Context, id uuid.UUID, email string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET email = $2, edit_field = '', updated_at = NOW() WHERE id = $1`, id, email)
	return err
}

func (r *UsersRepo) SetLinkedIn(ctx context.Context, id uuid.UUID, url string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET linkedin_url = $2, edit_field = '', updated_at = NOW() WHERE id = $1`, id, url)
	return err
}

func (r *UsersRepo) SetGitHub(ctx context.Context, id uuid.UUID, url string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET github_url = $2, edit_field = '', updated_at = NOW() WHERE id = $1`, id, url)
	return err
}

// ApplyContactInfo updates non-empty contact fields from a CV onto the user profile.
func (r *UsersRepo) ApplyContactInfo(ctx context.Context, id uuid.UUID, email, phone, linkedIn, github string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET
			email = CASE WHEN $2 <> '' THEN $2 ELSE email END,
			phone = CASE WHEN $3 <> '' THEN $3 ELSE phone END,
			linkedin_url = CASE WHEN $4 <> '' THEN $4 ELSE linkedin_url END,
			github_url = CASE WHEN $5 <> '' THEN $5 ELSE github_url END,
			updated_at = NOW()
		WHERE id = $1`,
		id, email, phone, linkedIn, github,
	)
	return err
}

func (r *UsersRepo) SetEditField(ctx context.Context, id uuid.UUID, field models.ProfileEditField) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET edit_field = $2, context_edit = '', edit_cv_id = NULL, updated_at = NOW()
		WHERE id = $1`, id, string(field))
	return err
}

func (r *UsersRepo) SetContextEdit(ctx context.Context, id uuid.UUID, cvID uuid.UUID, field models.ContextEditField) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET context_edit = $2, edit_cv_id = $3, edit_field = '', updated_at = NOW()
		WHERE id = $1`, id, string(field), cvID)
	return err
}

func (r *UsersRepo) ClearEditState(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET edit_field = '', context_edit = '', edit_cv_id = NULL, updated_at = NOW()
		WHERE id = $1`, id)
	return err
}

func (r *UsersRepo) SetPreferencesRaw(ctx context.Context, id uuid.UUID, raw json.RawMessage) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE users SET preferences = $2, updated_at = NOW() WHERE id = $1`, id, raw)
	return err
}
