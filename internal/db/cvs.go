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

type CVsRepo struct {
	pool *pgxpool.Pool
}

func NewCVsRepo(pool *pgxpool.Pool) *CVsRepo {
	return &CVsRepo{pool: pool}
}

const cvColumns = `id, user_id, title, storage_path, telegram_file_id, telegram_message_id,
	status::text, is_active, context, plain_text, error_message, created_at, updated_at`

func scanCV(row pgx.Row) (*models.CV, error) {
	var c models.CV
	var status string
	err := row.Scan(
		&c.ID, &c.UserID, &c.Title, &c.StoragePath, &c.TelegramFileID, &c.TelegramMessageID,
		&status, &c.IsActive, &c.Context, &c.PlainText, &c.ErrorMessage, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	c.Status = models.CVStatus(status)
	return &c, nil
}

func (r *CVsRepo) Create(ctx context.Context, tx pgx.Tx, id, userID uuid.UUID, title, storagePath string, telegramFileID *string) (*models.CV, error) {
	q := `INSERT INTO cvs (id, user_id, title, storage_path, telegram_file_id, status)
		VALUES ($1, $2, $3, $4, $5, 'pending')
		RETURNING ` + cvColumns

	var row pgx.Row
	if tx != nil {
		row = tx.QueryRow(ctx, q, id, userID, title, storagePath, telegramFileID)
	} else {
		row = r.pool.QueryRow(ctx, q, id, userID, title, storagePath, telegramFileID)
	}
	c, err := scanCV(row)
	if err != nil {
		return nil, fmt.Errorf("create cv: %w", err)
	}
	return c, nil
}

func (r *CVsRepo) GetByID(ctx context.Context, id uuid.UUID) (*models.CV, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+cvColumns+` FROM cvs WHERE id = $1`, id)
	c, err := scanCV(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get cv: %w", err)
	}
	return c, nil
}

func (r *CVsRepo) ListByUser(ctx context.Context, userID uuid.UUID) ([]models.CV, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+cvColumns+` FROM cvs WHERE user_id = $1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []models.CV
	for rows.Next() {
		c, err := scanCV(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (r *CVsRepo) Delete(ctx context.Context, id, userID uuid.UUID) (*models.CV, error) {
	row := r.pool.QueryRow(ctx, `
		DELETE FROM cvs WHERE id = $1 AND user_id = $2
		RETURNING `+cvColumns, id, userID)
	c, err := scanCV(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("delete cv: %w", err)
	}
	return c, nil
}

// ResetFailed moves a failed CV back to pending. A row that is not failed is left unchanged.
func (r *CVsRepo) ResetFailed(ctx context.Context, tx pgx.Tx, id, userID uuid.UUID) (bool, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE cvs SET status = 'pending', error_message = NULL, updated_at = NOW()
		WHERE id = $1 AND user_id = $2 AND status = 'failed'`, id, userID)
	if err != nil {
		return false, fmt.Errorf("reset failed cv: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *CVsRepo) SetStatus(ctx context.Context, id uuid.UUID, status models.CVStatus, errMsg *string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE cvs SET status = $2, error_message = $3, updated_at = NOW() WHERE id = $1`,
		id, status, errMsg)
	return err
}

func (r *CVsRepo) SetContext(ctx context.Context, id uuid.UUID, contextJSON json.RawMessage) error {
	return r.SetContextAndText(ctx, id, contextJSON, nil)
}

// SetContextAndText stores the Search Profile JSON and optional cleaned CV plain text.
func (r *CVsRepo) SetContextAndText(ctx context.Context, id uuid.UUID, contextJSON json.RawMessage, plainText *string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE cvs SET context = $2, plain_text = COALESCE($3, plain_text),
			status = 'ready', error_message = NULL, updated_at = NOW()
		WHERE id = $1`, id, contextJSON, plainText)
	return err
}

func (r *CVsRepo) UpdateContextRaw(ctx context.Context, id, userID uuid.UUID, contextJSON json.RawMessage) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE cvs SET context = $3, updated_at = NOW()
		WHERE id = $1 AND user_id = $2`, id, userID, contextJSON)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (r *CVsRepo) UpdateTitle(ctx context.Context, id, userID uuid.UUID, title string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE cvs SET title = $3, updated_at = NOW()
		WHERE id = $1 AND user_id = $2`, id, userID, title)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (r *CVsRepo) SetTelegramFileID(ctx context.Context, id uuid.UUID, fileID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE cvs SET telegram_file_id = $2, updated_at = NOW() WHERE id = $1`, id, fileID)
	return err
}

func (r *CVsRepo) SetTelegramMessageID(ctx context.Context, id uuid.UUID, msgID int) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE cvs SET telegram_message_id = $2, updated_at = NOW() WHERE id = $1`, id, msgID)
	return err
}

func (r *CVsRepo) SetActive(ctx context.Context, id, userID uuid.UUID, active bool) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE cvs SET is_active = $3, updated_at = NOW()
		WHERE id = $1 AND user_id = $2`, id, userID, active)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (r *CVsRepo) ListActiveReadyByUser(ctx context.Context, userID uuid.UUID) ([]models.CV, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+cvColumns+` FROM cvs
		WHERE user_id = $1 AND is_active = TRUE AND status = 'ready'
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []models.CV
	for rows.Next() {
		c, err := scanCV(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (r *CVsRepo) BeginTx(ctx context.Context) (pgx.Tx, error) {
	return r.pool.Begin(ctx)
}

func (r *CVsRepo) Pool() *pgxpool.Pool {
	return r.pool
}
