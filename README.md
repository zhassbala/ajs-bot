# CV Extractor App

Telegram bot + Go worker that digests CVs via local Ollama into a layered Search Profile JSON (`candidate` / `search` / `contact`) with categorized skills and exclude keywords.

## Stack

- Go (`cmd/bot`, `cmd/worker`)
- Postgres + [River](https://riverqueue.com) jobs
- Telegram (telebot.v3)
- Ollama for SLM extraction

## Quick start

```bash
# 1. Postgres
docker compose up -d

# 2. Env
cp .env.example .env
# set TELEGRAM_BOT_TOKEN=

# 3. Run (two terminals)
go run ./cmd/worker
go run ./cmd/bot
```

Requires Ollama running with your chosen model (`OLLAMA_MODEL`, default `qwen2.5:latest`).

## Admin CLI

Inspect worker liveness and digest job health (DB-only — no Telegram token needed):

```bash
go run ./cmd/admin status              # worker up/down + CV/job counts + alerts
go run ./cmd/admin jobs --state running
go run ./cmd/admin cvs --status failed
go run ./cmd/admin stuck --older 10m   # pending/processing too long
go run ./cmd/admin show <cv-uuid>      # or numeric river job id
go run ./cmd/admin requeue <cv-uuid>   # reset + enqueue digest again
```

Worker “UP” means River holds an unexpired `river_leader` lease (only `cmd/worker` elects). Stuck pending CVs with worker DOWN usually means the worker process isn’t running.

## Bot commands

| Command | Action |
|---------|--------|
| `/start` | Onboard (name → surname → PDF CV) |
| `/profile` | View/edit phone, LinkedIn, GitHub |
| `/cvs` | List / view context / edit / download / delete |
| `/addcv` | Upload another PDF (triggers digest) |
| `/cancel` | Abort current edit |

## Layout

```
cmd/bot          Telegram long-poll
cmd/worker       River digest consumer
cmd/admin        Ops CLI (worker/job/CV status, requeue)
internal/admin   Admin queries
internal/digest  PDF extract + Ollama (from former main.go)
internal/jobs    JobEnqueuer + DigestCV (+ SearchJobs stub)
internal/bot     Handlers / FSM
data/cvs         Local PDF storage (gitignored)
```
