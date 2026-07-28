package admin

import (
	"time"

	"cv-extractor/internal/models"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Leader struct {
	Name      string
	LeaderID  string
	ElectedAt time.Time
	ExpiresAt time.Time
	Alive     bool
}

type Count struct {
	Key   string
	Count int64
}

type CVRow struct {
	ID           uuid.UUID
	UserID       uuid.UUID
	Title        string
	Status       models.CVStatus
	ErrorMessage *string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Age          time.Duration
}

type JobRow struct {
	ID          int64
	State       string
	Kind        string
	Attempt     int
	MaxAttempts int
	CVID        *string
	Errors      []byte // raw jsonb[]
	CreatedAt   time.Time
	ScheduledAt time.Time
	AttemptedAt *time.Time
	FinalizedAt *time.Time
	AttemptedBy []string
	Args        []byte
}

type AttemptError struct {
	At      time.Time `json:"at"`
	Attempt int       `json:"attempt"`
	Error   string    `json:"error"`
}

type Overview struct {
	Leader       *Leader
	CVCounts     []Count
	JobCounts    []Count
	StuckCVs     []CVRow
	ActiveJobs   []JobRow // available/running/retryable/scheduled
	OldestAvail  *time.Duration
	RunningCount int64
}

type Store struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}
