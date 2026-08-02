package digest

import (
	"fmt"
	"strings"

	"cv-extractor/internal/models"
)

// GenerateCoverLetter creates a short, tailored cover letter for a vacancy.
// It references the job role, company, and a few matched skills from the stack.
func GenerateCoverLetter(profile CVProfile, jobCtx JobContext, vac models.Vacancy) string {
	var b strings.Builder

	role := strings.TrimSpace(jobCtx.Role)
	if role == "" {
		role = strings.TrimSpace(profile.Candidate.PrimaryRole.Value)
	}
	if role == "" {
		role = "software engineer"
	}

	company := "your company"
	if vac.Company != nil && *vac.Company != "" {
		company = *vac.Company
	}

	fmt.Fprintf(&b, "Dear Hiring Manager at %s,\n\n", company)
	fmt.Fprintf(&b, "I am writing to express my interest in the %s role. ", role)

	if profile.Candidate.YearsExperience.Value > 0 {
		fmt.Fprintf(&b, "With %d years of experience, ", profile.Candidate.YearsExperience.Value)
	}

	skills := matchedSkills(profile, jobCtx)
	b.WriteString("I bring strong skills in ")
	if len(skills) > 0 {
		b.WriteString(strings.Join(skills, ", "))
	} else {
		b.WriteString("relevant technologies")
	}
	b.WriteString(". ")

	if len(jobCtx.RequiredStack) > 0 {
		b.WriteString("My background aligns with the role's requirements, and I am confident I can contribute to your team.")
	} else {
		b.WriteString("I am confident my background aligns with the role and I would love to contribute to your team.")
	}

	return b.String()
}

// matchedSkills returns up to 5 skills from the candidate's profile that match
// the job's required or nice-to-have stack. Falls back to language skills.
func matchedSkills(profile CVProfile, jobCtx JobContext) []string {
	cvSkills := make(map[string]struct{})
	add := func(items []SkillItem) {
		for _, it := range items {
			s := strings.ToLower(strings.TrimSpace(it.Name))
			if s != "" {
				cvSkills[s] = struct{}{}
			}
		}
	}
	add(profile.Candidate.Skills.Languages)
	add(profile.Candidate.Skills.Frameworks)
	add(profile.Candidate.Skills.Databases)
	add(profile.Candidate.Skills.Cloud)
	add(profile.Candidate.Skills.Testing)
	add(profile.Candidate.Skills.DevOps)
	add(profile.Candidate.Skills.Tools)

	var out []string
	seen := make(map[string]struct{})
	for _, src := range [][]string{jobCtx.RequiredStack, jobCtx.NiceStack} {
		for _, s := range src {
			s = strings.ToLower(strings.TrimSpace(s))
			if s == "" {
				continue
			}
			if _, has := cvSkills[s]; !has {
				continue
			}
			if _, ok := seen[s]; ok {
				continue
			}
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}

	if len(out) == 0 {
		out = SkillNames(profile.Candidate.Skills.Languages)
	}
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}
