# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What This Is

LabTrace (溯源健康) — personal longitudinal lab-test data management platform. Go binary serving a Vue 3 SPA frontend backed by SQLite. Users batch-digitize lab reports via Alibaba Cloud OCR, normalize units, match reference intervals, and visualize health trends over time. Chinese UI throughout.

Not a single-file deployment: the binary must run next to `web/` and `.env` (relative paths).

**Security posture**: no login authentication; binds `127.0.0.1` by default (`HOST` in `.env`) — `HOST=0.0.0.0` exposes all medical data to the LAN. Backups are plaintext zip (no encryption). Never commit `.env` or `.codex/config.toml`.

## Commands

```bash
cp .env.example .env          # first-time setup (OCR creds optional)
CGO_ENABLED=1 go build -o labtrace .   # compile (CGO required)
make build                    # vet + compile with -ldflags "-s -w"
make dev                      # debug mode (GIN_MODE=debug, logs to dev.log)
make run                      # release mode (logs to labtrace.log)
make stop                     # graceful shutdown via PID file (identity-checked)
make clean                    # remove build artifacts/logs here, preserves data/; refuses while running
make test                     # run all tests
make lint                     # go vet + gofmt check
make audit                    # read-only mapping audit; run after changing matching rules
make rebuild                  # clean + build
make restart                  # stop + run
```

Default URL: `http://127.0.0.1:8080` (`HOST`/`PORT` from environment or `.env`, environment wins). Windows: `labtrace.ps1` mirrors these commands. CI (`.github/workflows/ci.yml`, Dependabot) runs on GitHub only; the repo is also pushed to Codeup, so run `make lint && make test` locally before pushing there.

## Architecture

```
main.go              → entry, route registration (76 /api/v1 routes + GET /api/csrf-token), graceful shutdown
internal/
  config/            → .env parsing via godotenv (env vars win), Config struct
  database/          → sqlite3 open/close (WAL, MaxOpenConns=2), idempotent DDL migrations (15 tables), seed.go is a no-op
  models/            → domain structs + APIResponse helpers (Success/Error)
  handlers/          → 18 handler files — thin HTTP layer, call DB or services directly
  services/          → business logic (OCR parse/map/quota, unit convert, ref matching, flag calc, dedup, backup, audit, calc validation, imaging OCR, vendor check)
  middleware/         → CORS + CSRF + rate limiting
web/                 → static frontend (local vendor Vue 3/Tailwind/ECharts/pdf.js, no build step, no CDN)
  vendor/            → committed third-party JS (keep license headers)
  js/views/          → 11 view components
  js/components/     → 6 reusable components
data/                → runtime state: labtrace.db, uploads/, backups/ — gitignored, never delete carelessly
```

## Key Patterns

- **No repository/DAO layer**: handlers access `database.DB` (package-level global `*sql.DB`) directly
- **Raw SQL everywhere**: `?` placeholders, no ORM
- **Uniform API responses**: `models.Success(data)` / `models.Error(msg)` → `{"code": 0|1, "message": "...", "data": ...}`
- **SQLite WAL mode**: `SetMaxOpenConns(2)` — single-writer concurrency, never open concurrent write transactions, never query the global DB while holding a write transaction
- **Idempotent migrations**: run on boot via `CREATE TABLE IF NOT EXISTS` + `ALTER TABLE` ignoring "column already exists"
- **No seed data**: `seed.go` is intentionally a no-op; all dictionaries are user-created at runtime
- **Frontend**: hash-based routing (`#dashboard`, `#ocr`, etc.), Vue 3 components via local `<script>` tags with cache-busting `?v=N` params — no webpack/vite/bundler
- **UI design system**: CSS variables in `web/css/app.css` define a design token system (colors, spacing, shadows); components in `web/js/components/data-table.js`, `crud-modal.js` etc. implement a shared visual style

## Gotchas

- **`.env` is optional** and there is **no DB_KEY / no backup encryption** — older docs claiming AES-256-GCM were wrong
- **OCR credentials optional**: server starts without them, OCR upload fails at runtime; monthly quota is enforced
- **Security switches**: `CSRF_ENABLED=false`, `RATE_LIMIT_ENABLED=false`, `DEV_MODE=true` weaken protections (see `.env.example`); never set in production
- **`data/` directory is runtime state**: `make clean` preserves it; deleting it destroys all user data
- **Tests**: two files in `internal/services/` (`ocr_parser_test.go`, `dedup_service_test.go`); add table-driven tests when touching flag/reference/trend/backup logic
- **Binary named `labtrace`** is gitignored; Go module name is also `labtrace`; requires Go 1.25
- **`GIN_MODE`** set by Makefile/ps1 targets as environment variable, not read from `.env`
- **`go.sum` indirect deps**: Gin pulls in sonic, quic-go, base64x etc. — don't prune them
- **Secrets**: git history once contained a plaintext cloud token (`.codex/config.toml`) and unredacted health details in bugfix docs; current tree is cleaned/redacted, rotation/history cleanup is the owner's decision. Never paste real tokens or personal health data into docs or commits

## API Routes

76 routes under `/api/v1`, plus `GET /api/csrf-token`. Key groups: `/subjects`, `/hospitals`, `/test-items`, `/test-items/:id/aliases`, `/test-items/:id/reference-intervals`, `/unit-conversions`, `/calculation-rules`, `/ocr/upload`, `/reports`, `/reports/:id/confirm`, `/reports/:id/import`, `/reports/:id/re-ocr`, `/hospital-rules`, `/trend/data`, `/dashboard/summary`, `/dashboard/anomalies`, `/backups`, `/audit-logs`, `/imaging-reports`, `/batch/*`. Full route list in `main.go`.

## Relevant Docs

- `README.md` / `README_eng.md` — overview, API table, security notes
- `docs/requirements/` — PRD documents
- `docs/bugfix/` — bug fix records (redacted 2026-12-31)
- `docs/code-review/` and `docs/codeReviewReports/` — review reports with status annotations
