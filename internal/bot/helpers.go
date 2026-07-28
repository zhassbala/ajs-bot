package bot

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	tele "gopkg.in/telebot.v3"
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
