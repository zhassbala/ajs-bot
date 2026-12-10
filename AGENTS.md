# ajs-bot

Private Go Telegram bot (`cv-extractor`). Upload a PDF CV, run `/search` on Workable, review cards, and prepare an application draft. OpenAI is the only LLM. Go rules decide what gets sent; shadow evaluation only compares.

## GitHub

- Repo: https://github.com/zhassbala/ajs-bot
- Roadmap: https://github.com/zhassbala/ajs-bot/issues/12
- Milestone 1, this release: https://github.com/zhassbala/ajs-bot/milestone/1 — issues #1–#7
- Milestone 2 stays later: Greenhouse, a scraper pilot, vacancy lifecycle, and Decisions experiments. Do not start it unless asked.
- Milestone 3 is exploration only: https://github.com/zhassbala/ajs-bot/milestone/3 — issues #13–#17. Control, audit, and a client beyond the bot. Do not implement it unless asked.

`gh` can read this repo. Change issue status only when the user asks, or after the change is on the remote.

## Secrets and local run

- `.env` is gitignored. Never print `OPENAI_API_KEY`, `TELEGRAM_BOT_TOKEN`, CV text, contacts, or prompts, and do not pass them to other agents, GitHub, or logs.
- The app database is `docker compose up -d`: user `cv`, database `cv_extractor`, `127.0.0.1:5432`. A host Postgres on 5432 blocks Docker. Do not start a second bot poller while one is already running.
- Access is `TELEGRAM_ALLOWED_USERNAME` without `@`, private chat only. An empty username makes `/start` return the numeric id and username and does not run the product. The worker refuses to start without the username.
- `PERIODIC_SEARCH_ENABLED` and `SHADOW_EVALUATION_ENABLED` stay false until the user asks. Do not push or deploy unless asked.

## Money and matching

- The budget day is Asia/Almaty: 100 paid attempts, at most 70 for the main search. One vacancy extraction is one search attempt. When the budget runs out, keep the finished part and say so.
- Dollar amounts live in `llm_calls`. Read them with `go run ./cmd/admin spend --days 30`. The worker log is not the bill.
- A remote vacancy's own listing location is not a residency lock. A country list that names somewhere else still excludes.

## Checks

Use Go 1.26.5. Integration tests need `AJS_TEST_DATABASE_URL` on a disposable database. Run `go test ./...`, `go vet ./...`, and `go test -race ./...`. Tests must not call the paid API.
