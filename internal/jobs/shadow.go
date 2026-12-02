package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strings"
	"time"

	"cv-extractor/internal/db"
	"cv-extractor/internal/digest"
	"cv-extractor/internal/openai"
	"cv-extractor/internal/providers"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

const QueueShadow = "shadow"
const ShadowRubricVersion = "1"

type ShadowArgs struct {
	PairID  string `json:"pair_id"`
	retryAt time.Time
}

func (ShadowArgs) Kind() string { return "shadow_match" }

type ShadowWorker struct {
	river.WorkerDefaults[ShadowArgs]
	Repo      *db.ShadowRepo
	CVs       *db.CVsRepo
	Vacancies *db.VacanciesRepo
	AI        *AIService
	Enabled   bool
}

func ScheduleShadow(ctx context.Context, repo *db.ShadowRepo, client *river.Client[pgx.Tx], model string, runID uuid.UUID) error {
	return repo.Schedule(ctx, runID, model, ShadowRubricVersion, func(tx pgx.Tx, id uuid.UUID) error {
		_, err := client.InsertTx(ctx, tx, ShadowArgs{PairID: id.String()}, &river.InsertOpts{Queue: QueueShadow, MaxAttempts: 3})
		return err
	})
}

func (*ShadowWorker) Timeout(*river.Job[ShadowArgs]) time.Duration { return 2 * time.Minute }

func (*ShadowWorker) NextRetry(job *river.Job[ShadowArgs]) time.Time { return job.Args.retryAt }

func (w *ShadowWorker) Work(ctx context.Context, job *river.Job[ShadowArgs]) error {
	if !w.Enabled {
		return nil
	}
	pairID, err := uuid.Parse(job.Args.PairID)
	if err != nil {
		return river.JobCancel(fmt.Errorf("invalid shadow pair ID: %w", err))
	}
	pair, err := w.Repo.Get(ctx, pairID)
	if err != nil || pair == nil || pair.State != "pending" {
		return err
	}
	err = w.evaluate(ctx, *pair)
	switch {
	case errors.Is(err, db.ErrLLMBudgetExhausted):
		return w.Repo.Skip(ctx, pair.ID, "budget_skipped")
	case permanentAIError(err), err != nil && job.Attempt >= job.MaxAttempts:
		slog.Warn("shadow evaluation did not complete", "run_id", pair.RunID, "pair_id", pair.ID)
		return w.Repo.Skip(ctx, pair.ID, "failed")
	default:
		job.Args.retryAt = aiRetryAt(err)
		return err
	}
}

func (w *ShadowWorker) evaluate(ctx context.Context, pair db.ShadowPair) error {
	cv, err := w.CVs.GetByID(ctx, pair.CVID)
	if err != nil || cv == nil {
		return err
	}
	vacancy, err := w.Vacancies.GetByID(ctx, pair.VacancyID)
	if err != nil || vacancy == nil {
		return err
	}

	var profile digest.CVProfile
	if err := json.Unmarshal(cv.Context, &profile); err != nil {
		return fmt.Errorf("decode profile for shadow evaluation: %w", err)
	}
	facts := shadowFacts(profile)
	if w.AI == nil || w.AI.client == nil {
		return ErrAIUnavailable
	}
	model := w.AI.client.Model()
	raw := providers.RawVacancy{
		Title: vacancy.Title, Company: vacancy.Company, Location: vacancy.Location,
		Workplace: vacancy.Workplace, EmploymentType: vacancy.EmploymentType, Description: vacancy.Description,
	}
	vacancyText := digest.VacancyText(raw)
	var jobContext digest.JobContext
	if len(vacancy.JobContext) > 0 {
		if err := json.Unmarshal(vacancy.JobContext, &jobContext); err != nil {
			return fmt.Errorf("decode vacancy context for shadow evaluation: %w", err)
		}
	}
	cacheInput, err := json.Marshal([]any{
		ShadowRubricVersion, model, facts, profile.Preferences.Region, vacancyText, jobContext,
	})
	if err != nil {
		return err
	}
	key := fmt.Sprintf("%x", sha256.Sum256(cacheInput))
	cached, err := w.Repo.FindCached(ctx, key)
	if err != nil {
		return err
	}
	if cached != nil {
		return w.recordResult(ctx, pair, key, "cache_hit", model, vacancy.Provider, *cached)
	}

	call := db.LLMCall{Operation: db.LLMOperationShadow, RunID: &pair.RunID, PairID: &pair.ID, Source: vacancy.Provider}
	if len(vacancy.JobContext) == 0 {
		jobContext, err = callAI(ctx, w.AI, call, func(ctx context.Context) (digest.JobContext, openai.Usage, error) {
			return w.AI.client.GenerateJobContext(ctx, vacancyText)
		})
		if err != nil {
			return err
		}
	}
	requirements, groups := shadowRequirements(jobContext, vacancyText)
	if len(requirements) == 0 {
		return w.Repo.Skip(ctx, pair.ID, "no_requirements")
	}
	assessments, err := callAI(ctx, w.AI, call, func(ctx context.Context) ([]openai.RequirementAssessment, openai.Usage, error) {
		return w.AI.client.AssessRequirements(ctx, openai.AssessmentInput{Requirements: requirements, Facts: facts})
	})
	if err != nil {
		return err
	}
	score, unknown := shadowScore(groups, assessments)
	evidence, err := json.Marshal(assessments)
	if err != nil {
		return err
	}
	result := db.ShadowResult{
		Score: score, RequiredUnknown: unknown, Evidence: evidence,
		Geography:         shadowGeography(jobContext, profile.Preferences.Region),
		WorkAuthorization: shadowWorkAuthorization(jobContext, vacancyText),
	}
	return w.recordResult(ctx, pair, key, "complete", model, vacancy.Provider, result)
}

func (w *ShadowWorker) recordResult(ctx context.Context, pair db.ShadowPair, key, state, model, source string, result db.ShadowResult) error {
	divergence := shadowDivergence(pair, result)
	if err := w.Repo.Complete(ctx, pair.ID, key, state, result, divergence); err != nil {
		return err
	}
	slog.Info("shadow evaluation recorded", "run_id", pair.RunID, "pair_id", pair.ID, "source", source,
		"go_decision", pair.GoDecision, "model", model, "rubric", ShadowRubricVersion, "state", state, "divergence", divergence)
	return nil
}

func shadowFacts(profile digest.CVProfile) []openai.Fact {
	facts := make([]openai.Fact, 0)
	seen := make(map[string]bool)
	add := func(text string) {
		text = strings.ToLower(strings.TrimSpace(text))
		if text == "" || seen[text] {
			return
		}
		seen[text] = true
		facts = append(facts, openai.Fact{ID: fmt.Sprintf("f%d", len(facts)+1), Text: text})
	}
	if value := profile.Candidate.PrimaryRole.Value; value != "" {
		add("Documented role: " + value)
	}
	if value := profile.Candidate.Seniority.Value; value != "" && !strings.EqualFold(value, "unknown") {
		add("Documented seniority: " + value)
	}
	if years := profile.Candidate.YearsExperience.Value; years > 0 {
		add(fmt.Sprintf("Documented total experience: %d years", years))
	}
	skills := profile.Candidate.Skills
	for _, group := range [][]digest.SkillItem{skills.Languages, skills.Frameworks, skills.Databases,
		skills.Cloud, skills.Testing, skills.DevOps, skills.Tools} {
		for _, skill := range group {
			if skill.Name != "" && skill.Confidence > 0 {
				add("Documented skill: " + skill.Name)
			}
		}
	}
	return facts
}

const (
	shadowRequired = "required"
	shadowLevel    = "level"
	shadowNice     = "nice"
)

var statedYears = regexp.MustCompile(`(?i)\b(?:at least\s+|minimum(?: of)?\s+)?\d{1,2}(?:\s*[–-]\s*\d{1,2}|\+)?\s*(?:years?|yrs?)\s+(?:of\s+)?(?:(?:relevant|professional|industry|work)\s+)?experience(?:\s+(?:with|in)\s+[A-Za-z][A-Za-z0-9.+#-]*)?`)

func shadowRequirements(job digest.JobContext, vacancyText string) ([]openai.Requirement, map[string]string) {
	var requirements []openai.Requirement
	groups := make(map[string]string)
	seen := make(map[string]bool)
	add := func(group, text string) {
		text = strings.TrimSpace(text)
		if text == "" || strings.EqualFold(text, "unknown") || seen[group+text] {
			return
		}
		seen[group+text] = true
		id := fmt.Sprintf("r%d", len(requirements)+1)
		requirements = append(requirements, openai.Requirement{ID: id, Text: text})
		groups[id] = group
	}
	for _, skill := range job.RequiredStack {
		add(shadowRequired, skill)
	}
	if level := strings.TrimSpace(job.Seniority); level != "" && !strings.EqualFold(level, "unknown") {
		add(shadowLevel, "Role seniority: "+level)
	}
	for _, experience := range statedYears.FindAllString(vacancyText, 8) {
		add(shadowLevel, experience)
	}
	for _, skill := range job.NiceStack {
		add(shadowNice, skill)
	}
	return requirements, groups
}

func shadowScore(groups map[string]string, assessments []openai.RequirementAssessment) (int, bool) {
	counts := make(map[string]int)
	scores := make(map[string]float64)
	requiredUnknown := false
	for _, assessment := range assessments {
		group := groups[assessment.RequirementID]
		counts[group]++
		switch assessment.Status {
		case openai.AssessmentSupported:
			scores[group]++
		case openai.AssessmentPartial:
			scores[group] += 0.5
		case openai.AssessmentUnknown:
			requiredUnknown = requiredUnknown || group == shadowRequired
		}
	}
	var weighted, available float64
	for _, bucket := range []struct {
		group  string
		weight float64
	}{{shadowRequired, 70}, {shadowLevel, 20}, {shadowNice, 10}} {
		if count := counts[bucket.group]; count > 0 {
			weighted += bucket.weight * scores[bucket.group] / float64(count)
			available += bucket.weight
		}
	}
	if available == 0 {
		return 0, requiredUnknown
	}
	return int(math.Round(100 * weighted / available)), requiredUnknown
}

func shadowGeography(job digest.JobContext, cvRegion digest.ConfidentString) string {
	if len(job.EligibleRegions) == 0 {
		return "unspecified"
	}
	candidate := strings.TrimSpace(cvRegion.Value)
	if candidate == "" || cvRegion.Confidence == 0 {
		return "unknown"
	}
	for _, region := range job.EligibleRegions {
		if strings.EqualFold(strings.TrimSpace(region), candidate) ||
			strings.EqualFold(region, "worldwide") || strings.EqualFold(region, "global") {
			return "supported"
		}
	}
	// A location string alone is insufficient to rule out moving or a regional synonym.
	return "unknown"
}

var authorizationRequirement = regexp.MustCompile(`(?i)\b(?:authori[sz](?:ed|ation) to work|right to work|work authori[sz]ation|work permit)\b`)

func shadowWorkAuthorization(context digest.JobContext, vacancyText string) string {
	if authorizationRequirement.MatchString(vacancyText) {
		return "unknown"
	}
	switch context.VisaSponsorship {
	case "yes":
		return "sponsorship_offered"
	case "no":
		return "sponsorship_unavailable"
	default:
		return "unspecified"
	}
}

func shadowDivergence(pair db.ShadowPair, result db.ShadowResult) []string {
	codes := make([]string, 0, 3)
	goPassed := pair.GoDecision == "eligible"
	shadowPassed := result.Score >= pair.MinimumScore
	switch {
	case shadowPassed && !goPassed:
		codes = append(codes, "go_excludes_shadow_eligible")
		if pair.GoDecision == "prefiltered" {
			codes = append(codes, "prefilter_excludes_shadow_eligible")
		}
	case goPassed && !shadowPassed:
		codes = append(codes, "go_eligible_shadow_below_threshold")
	}
	if result.RequiredUnknown {
		codes = append(codes, "required_unknown")
	}
	return codes
}
