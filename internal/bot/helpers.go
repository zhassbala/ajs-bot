package bot

import (
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"

	"cv-extractor/internal/models"

	tele "gopkg.in/telebot.v3"
)

const (
	btnProfile = "👤 Profile"
	btnMyCVs   = "📄 My CVs"
	btnAddCV   = "➕ Add CV"
	btnSearch  = "🔍 Search jobs"
	btnJobs    = "💼 Matched jobs"
	btnSaved   = "⭐ Saved"
)

func (a *App) downloadFile(doc *tele.Document) (io.ReadCloser, error) {
	f, err := a.Bot.FileByID(doc.FileID)
	if err != nil {
		return nil, err
	}
	url := a.Bot.URL + "/file/bot" + a.Bot.Token + "/" + f.FilePath
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("telegram file http %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// telebot only splits Unique/Data for dedicated \f handlers; OnCallback gets raw "\funique|payload"
func parseCallback(raw string) (unique, payload string) {
	raw = strings.TrimPrefix(raw, "\f")
	parts := strings.SplitN(raw, "|", 2)
	unique = parts[0]
	if len(parts) == 2 {
		payload = parts[1]
	}
	return unique, payload
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func splitCSVLower(s string) []string {
	parts := splitCSV(s)
	for i, p := range parts {
		parts[i] = strings.ToLower(p)
	}
	return parts
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func esc(s string) string {
	return html.EscapeString(s)
}

func homeKeyboard() *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{ResizeKeyboard: true}
	m.Reply(
		m.Row(m.Text(btnSearch), m.Text(btnJobs)),
		m.Row(m.Text(btnSaved)),
		m.Row(m.Text(btnProfile), m.Text(btnMyCVs)),
		m.Row(m.Text(btnAddCV)),
	)
	return m
}

func forceReply(placeholder string) *tele.ReplyMarkup {
	return &tele.ReplyMarkup{
		ForceReply:  true,
		Placeholder: placeholder,
	}
}

func respondToast(c tele.Context, text string) {
	_ = c.Respond(&tele.CallbackResponse{Text: text, ShowAlert: false})
}

// dropUnchangedEdit swallows Telegram's "message is not modified" 400.
// A second tap on the same button edits the message to the content it already has.
func dropUnchangedEdit(next tele.HandlerFunc) tele.HandlerFunc {
	return func(c tele.Context) error {
		err := next(c)
		if err == nil || !unchangedMessage(err) {
			return err
		}
		if c.Callback() != nil {
			_ = c.Respond()
		}
		return nil
	}
}

func unchangedMessage(err error) bool {
	return errors.Is(err, tele.ErrSameMessageContent) || errors.Is(err, tele.ErrMessageNotModified)
}

func statusLabel(s models.CVStatus) string {
	switch s {
	case models.CVStatusPending:
		return "⏳ Queued"
	case models.CVStatusProcessing:
		return "🔄 Digesting…"
	case models.CVStatusReady:
		return "✅ Ready"
	case models.CVStatusFailed:
		return "❌ Failed"
	default:
		return string(s)
	}
}

func fieldLabel(f models.ContextEditField) string {
	switch f {
	case models.ContextEditTitle:
		return "Title"
	case models.ContextEditPrimaryRole:
		return "Primary role"
	case models.ContextEditSeniority:
		return "Seniority"
	case models.ContextEditQueries:
		return "Search queries"
	case models.ContextEditMustHave:
		return "Must-have keywords"
	case models.ContextEditNiceToHave:
		return "Nice-to-have keywords"
	case models.ContextEditExcludeKeywords:
		return "Exclude keywords"
	case models.ContextEditSkillLanguages:
		return "Languages"
	case models.ContextEditSkillFrameworks:
		return "Frameworks"
	case models.ContextEditSkillDatabases:
		return "Databases"
	case models.ContextEditSkillCloud:
		return "Cloud"
	case models.ContextEditSkillTesting:
		return "Testing"
	case models.ContextEditSkillDevOps:
		return "DevOps"
	case models.ContextEditSkillTools:
		return "Tools"
	case models.ContextEditDomains:
		return "Domains"
	default:
		return string(f)
	}
}

const somethingWrong = "Something went wrong, try again."
