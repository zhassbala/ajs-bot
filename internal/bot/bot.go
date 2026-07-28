package bot

import (
	"context"
	"log/slog"

	"cv-extractor/internal/db"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/models"
	"cv-extractor/internal/storage"

	tele "gopkg.in/telebot.v3"
)

type App struct {
	Bot      *tele.Bot
	Users    *db.UsersRepo
	CVs      *db.CVsRepo
	Store    *storage.Store
	Enqueuer jobs.JobEnqueuer
}

func New(token string, users *db.UsersRepo, cvs *db.CVsRepo, store *storage.Store, enqueuer jobs.JobEnqueuer) (*App, error) {
	b, err := tele.NewBot(tele.Settings{
		Token:  token,
		Poller: &tele.LongPoller{Timeout: 10},
	})
	if err != nil {
		return nil, err
	}
	app := &App{Bot: b, Users: users, CVs: cvs, Store: store, Enqueuer: enqueuer}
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
		{Text: "cancel", Description: "Cancel current edit"},
	})

	a.Bot.Handle("/start", a.handleStart)
	a.Bot.Handle("/profile", a.handleProfile)
	a.Bot.Handle("/cvs", a.handleCVs)
	a.Bot.Handle("/addcv", a.handleAddCV)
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
