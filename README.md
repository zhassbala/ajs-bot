# ajs-bot

A private Telegram bot and Go worker. Upload a PDF CV, run `/search` on Workable, and open **Prepare answers** from a vacancy card to get an application draft for review. The bot uses Go rules for vacancy selection and OpenAI Responses for CV extraction, vacancy facts, and draft answers.

## Run locally

1. Start PostgreSQL with `docker compose up -d`.
2. For a fresh setup, copy `.env.example` to `.env` and set `TELEGRAM_BOT_TOKEN`, `TELEGRAM_ALLOWED_USERNAME` without `@`, and `OPENAI_API_KEY`. The bot only accepts commands, documents, and callbacks from that username in a private chat. Leave the username empty and send `/start` to learn the numeric user id and current username; the bot does not run searches until the username is set.
3. Run these in separate terminals.

```sh
go run ./cmd/worker
go run ./cmd/bot
```

The worker and standalone PDF CLI use OpenAI. `OPENAI_MODEL` defaults to `gpt-6-luna`. The bot process and admin report commands can run without the OpenAI key. The worker and bot apply the PostgreSQL and River migrations on startup.

```sh
go run . -cv ./example.pdf
```

The PDF command writes a local profile JSON and uses the same PostgreSQL budget as the worker. Run the migrations before using it.

OpenAI calls use a 30-second timeout, 90 seconds for CV profile extraction, and `store: false`. Contact fields are filled locally. The PostgreSQL budget allows up to 100 attempts each day in Asia/Almaty, including up to 70 for the main search. A retry reserves another attempt. A search has a 15-minute deadline and delivers available matches if scoring or source queries are still incomplete. Cards without confirmed delivery remain accessible via `/jobs`.

## Telegram commands

- `/start` starts or resumes onboarding.
- `/profile` edits contacts and search preferences.
- `/cvs` and `/addcv` manage active CVs and PDF uploads.
- `/search` starts a Workable search or returns the active search.
- `/jobs` browses current matches and `/saved` opens saved cards.
- `/cancel` ends the current edit.

## Admin and calibration

```sh
go run ./cmd/admin status
go run ./cmd/admin jobs --state retryable
go run ./cmd/admin show <cv-uuid-or-river-job-id>
go run ./cmd/admin requeue <cv-uuid>
go run ./cmd/admin match-eval report --days 30
go run ./cmd/admin match-eval report --days 30 --format csv
go run ./cmd/admin match-eval label <pair-id> fit
go run ./cmd/admin match-eval calibrate
go run ./cmd/admin spend --days 30
```

The report counts source observations once per search and unique listings across the report period. A listing counts as additional for a source if no other source returned its canonical URL during that period. **Save** measures interest via distinct saved roles, and **Skip** is reported separately from manual fit labels. The cost columns show known OpenAI amounts and the number of attempts with unknown cost or usage. The stored GPT-6 Luna rate uses OpenAI's standard text pricing verified on 2026-12-02. [OpenAI model pricing](https://developers.openai.com/api/docs/models/gpt-6-luna#pricing)

`PERIODIC_SEARCH_ENABLED` and `SHADOW_EVALUATION_ENABLED` default to false. Periodic search runs every 12 hours when enabled. Shadow evaluation runs after delivery and samples up to three pairs, one strong, one borderline, and one weak or excluded. It uses the same daily OpenAI budget. The Go shadow rubric weights required skills, seniority and experience, and preferred skills at 70/20/10. When the vacancy omits a category, the remaining weights are scaled proportionately. The report flags missing evidence for required skills and shows geography and work authorization on separate fields.

See the [synthetic release smoke](docs/release-smoke.md) and [30-pair calibration fixture](testdata/match-eval/README.md).
