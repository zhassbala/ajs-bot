package providers

import (
	"context"
	"encoding/json"
	"time"
)

// SearchQuery carries one query plus optional filters for a provider.
type SearchQuery struct {
	Query           string
	DayRange        int
	Workplaces      []string
	EmploymentTypes []string
	Experience      []string
}

// RawVacancy is the normalized output of a provider search.
type RawVacancy struct {
	ExternalID     string
	URL            *string
	Company        *string
	Title          *string
	Description    *string
	Location       *string
	Workplace      *string
	EmploymentType *string
	PostedAt       *time.Time
	Fingerprint    string
	Raw            json.RawMessage
}

// Provider is a job-board source that can search for vacancies.
type Provider interface {
	Name() string
	Search(ctx context.Context, q SearchQuery) ([]RawVacancy, error)
}

// FormFetcher is an optional capability for providers that can fetch application forms.
type FormFetcher interface {
	FetchForm(ctx context.Context, externalID string) (json.RawMessage, error)
}
