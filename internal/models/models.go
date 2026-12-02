package models

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
)

type OnboardingStep string

const (
	OnboardingNone           OnboardingStep = "none"
	OnboardingAwaitFirstName OnboardingStep = "await_first_name"
	OnboardingAwaitLastName  OnboardingStep = "await_last_name"
	OnboardingAwaitCV        OnboardingStep = "await_cv"
	OnboardingDone           OnboardingStep = "done"
)

type CVStatus string

const (
	CVStatusPending    CVStatus = "pending"
	CVStatusProcessing CVStatus = "processing"
	CVStatusReady      CVStatus = "ready"
	CVStatusFailed     CVStatus = "failed"
)

// ProfileEditField tracks which profile field the user is editing via FSM.
type ProfileEditField string

const (
	EditNone     ProfileEditField = ""
	EditPhone    ProfileEditField = "phone"
	EditEmail    ProfileEditField = "email"
	EditLinkedIn ProfileEditField = "linkedin"
	EditGitHub   ProfileEditField = "github"
	EditAwaitCV  ProfileEditField = "await_cv_upload"
)

// ContextEditField tracks which CV context field is being edited.
type ContextEditField string

const (
	ContextEditNone            ContextEditField = ""
	ContextEditTitle           ContextEditField = "title"
	ContextEditPrimaryRole     ContextEditField = "primary_role"
	ContextEditSeniority       ContextEditField = "seniority"
	ContextEditQueries         ContextEditField = "queries"
	ContextEditMustHave        ContextEditField = "must_have"
	ContextEditNiceToHave      ContextEditField = "nice_to_have"
	ContextEditExcludeKeywords ContextEditField = "exclude_keywords"
	ContextEditSkillLanguages  ContextEditField = "skill_languages"
	ContextEditSkillFrameworks ContextEditField = "skill_frameworks"
	ContextEditSkillDatabases  ContextEditField = "skill_databases"
	ContextEditSkillCloud      ContextEditField = "skill_cloud"
	ContextEditSkillTesting    ContextEditField = "skill_testing"
	ContextEditSkillDevOps     ContextEditField = "skill_devops"
	ContextEditSkillTools      ContextEditField = "skill_tools"
	ContextEditDomains         ContextEditField = "domains"
	EditPrefLanguages          ProfileEditField = "pref_languages"
	EditPrefRegion             ProfileEditField = "pref_region"
	EditPrefTimezone           ProfileEditField = "pref_timezone"
	EditPrefIndustriesLike     ProfileEditField = "pref_industries_preferred"
	EditPrefIndustriesExclude  ProfileEditField = "pref_industries_excluded"
	EditPrefSalary             ProfileEditField = "pref_salary"
	EditPrefNotes              ProfileEditField = "pref_notes"
)

type User struct {
	ID               uuid.UUID        `json:"id"`
	TelegramID       int64            `json:"telegram_id"`
	TelegramUsername string           `json:"telegram_username,omitempty"`
	FirstName        string           `json:"first_name"`
	LastName         string           `json:"last_name"`
	Email            *string          `json:"email,omitempty"`
	Phone            *string          `json:"phone,omitempty"`
	LinkedInURL      *string          `json:"linkedin_url,omitempty"`
	GitHubURL        *string          `json:"github_url,omitempty"`
	OnboardingStep   OnboardingStep   `json:"onboarding_step"`
	EditField        ProfileEditField `json:"edit_field"`
	EditCVID         *uuid.UUID       `json:"edit_cv_id,omitempty"`
	ContextEdit      ContextEditField `json:"context_edit"`
	Preferences      json.RawMessage  `json:"preferences,omitempty"`
	CreatedAt        time.Time        `json:"created_at"`
	UpdatedAt        time.Time        `json:"updated_at"`
}

type CV struct {
	ID                uuid.UUID       `json:"id"`
	UserID            uuid.UUID       `json:"user_id"`
	Title             string          `json:"title"`
	StoragePath       string          `json:"storage_path"`
	TelegramFileID    *string         `json:"telegram_file_id,omitempty"`
	TelegramMessageID *int            `json:"telegram_message_id,omitempty"`
	Status            CVStatus        `json:"status"`
	IsActive          bool            `json:"is_active"`
	Context           json.RawMessage `json:"context,omitempty"`
	PlainText         *string         `json:"plain_text,omitempty"`
	ErrorMessage      *string         `json:"error_message,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

type MatchStatus string

const (
	MatchStatusNew       MatchStatus = "new"
	MatchStatusScored    MatchStatus = "scored"
	MatchStatusSent      MatchStatus = "sent"
	MatchStatusSaved     MatchStatus = "saved"
	MatchStatusDismissed MatchStatus = "dismissed"
	MatchStatusExcluded  MatchStatus = "excluded"
)

type Vacancy struct {
	ID              uuid.UUID       `json:"id"`
	Provider        string          `json:"provider"`
	ExternalID      string          `json:"external_id"`
	CanonicalURL    *string         `json:"canonical_url,omitempty"`
	LastSeen        time.Time       `json:"last_seen"`
	URL             *string         `json:"url,omitempty"`
	Company         *string         `json:"company,omitempty"`
	CompanyKey      *string         `json:"company_key,omitempty"`
	Title           *string         `json:"title,omitempty"`
	Description     *string         `json:"description,omitempty"`
	Location        *string         `json:"location,omitempty"`
	Workplace       *string         `json:"workplace,omitempty"`
	EmploymentType  *string         `json:"employment_type,omitempty"`
	PostedAt        *time.Time      `json:"posted_at,omitempty"`
	Fingerprint     *string         `json:"fingerprint,omitempty"`
	Raw             json.RawMessage `json:"raw,omitempty"`
	JobContext      json.RawMessage `json:"job_context,omitempty"`
	ApplicationForm json.RawMessage `json:"application_form,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
}

type Match struct {
	ID             uuid.UUID       `json:"id"`
	CVID           uuid.UUID       `json:"cv_id"`
	VacancyID      uuid.UUID       `json:"vacancy_id"`
	Score          *int            `json:"score,omitempty"`
	ScoreBreakdown json.RawMessage `json:"score_breakdown,omitempty"`
	FormAnswers    json.RawMessage `json:"form_answers,omitempty"`
	Status         MatchStatus     `json:"status"`
	CreatedAt      time.Time       `json:"created_at"`
}

type MatchWithVacancy struct {
	Match
	Vacancy Vacancy `json:"vacancy"`
}

func (u *User) DisplayName() string {
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name == "" {
		return "User"
	}
	return name
}
