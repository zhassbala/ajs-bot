package bot

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"cv-extractor/internal/db"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/models"
	"cv-extractor/internal/storage"

	tele "gopkg.in/telebot.v3"
)

type seenCallback struct {
	at time.Time
}

type App struct {
	Bot       *tele.Bot
	Users     *db.UsersRepo
	CVs       *db.CVsRepo
	Vacancies *db.VacanciesRepo
	Matches   *db.MatchesRepo
	Hidden    *db.HiddenCompaniesRepo
	Store     *storage.Store
	Enqueuer  jobs.JobEnqueuer

	cbMu   sync.Mutex
	cbSeen map[string]seenCallback
}

func New(token string, users *db.UsersRepo, cvs *db.CVsRepo, vacancies *db.VacanciesRepo, matches *db.MatchesRepo, hidden *db.HiddenCompaniesRepo, store *storage.Store, enqueuer jobs.JobEnqueuer) (*App, error) {
	b, err := tele.NewBot(tele.Settings{
		Token:     token,
		Poller:    &tele.LongPoller{Timeout: 10},
		ParseMode: tele.ModeHTML,
	})
	if err != nil {
		return nil, err
	}
	app := &App{
		Bot:       b,
		Users:     users,
		CVs:       cvs,
		Vacancies: vacancies,
		Matches:   matches,
		Hidden:    hidden,
		Store:     store,
		Enqueuer:  enqueuer,
		cbSeen:    make(map[string]seenCallback),
	}
	app.register()
	return app, nil
}

func (a *App) Start() {
	slog.Info("telegram bot started", "username", a.Bot.Me.Username)
	a.Bot.Start()
}

func (a *App) Stop() { a.Bot.Stop() }

func (a *App) register() {
	_ = a.Bot.SetCommands([]tele.Command{
		{Text: "start", Description: "Start / resume onboarding"},
		{Text: "profile", Description: "View and edit profile"},
		{Text: "cvs", Description: "List and manage CVs"},
		{Text: "addcv", Description: "Upload a new CV"},
		{Text: "search", Description: "Search jobs now"},
		{Text: "jobs", Description: "Browse matched jobs"},
		{Text: "cancel", Description: "Cancel current edit"},
	})

	a.Bot.Handle("/start", a.handleStart)
	a.Bot.Handle("/profile", a.handleProfile)
	a.Bot.Handle("/cvs", a.handleCVs)
	a.Bot.Handle("/addcv", a.handleAddCV)
	a.Bot.Handle("/search", a.handleSearch)
	a.Bot.Handle("/jobs", a.handleJobs)
	a.Bot.Handle("/cancel", a.handleCancel)
	a.Bot.Handle(tele.OnText, a.handleText)
	a.Bot.Handle(tele.OnDocument, a.handleDocument)
	a.Bot.Handle(tele.OnCallback, a.handleCallback)
}

func (a *App) requireUser(c tele.Context) (*models.User, error) {
	ctx := context.Background()
	u, err := a.Users.GetByTelegramID(ctx, c.Sender().ID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, c.Send("Send /start to begin.")
	}
	return u, nil
}

const callbackTTL = 2 * time.Minute

// seenCallbackID returns true if this callback was already processed.
func (a *App) seenCallbackID(id string) bool {
	if id == "" {
		return false
	}
	now := time.Now()
	a.cbMu.Lock()
	defer a.cbMu.Unlock()
	for k, v := range a.cbSeen {
		if now.Sub(v.at) > callbackTTL {
			delete(a.cbSeen, k)
		}
	}
	if _, ok := a.cbSeen[id]; ok {
		return true
	}
	a.cbSeen[id] = seenCallback{at: now}
	return false
}
