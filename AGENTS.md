# AGENTS.md — LabTrace

## Project overview

Personal longitudinal lab-test data management platform. Go binary serving a Vue 3 SPA frontend backed by SQLite. Medical data domain (blood tests, biochemistry panels), OCR ingestion via Alibaba Cloud, unit conversion, reference-range matching, trend charting, imaging report management.

**Not a single-file deployment**: the binary must run next to `web/` and `.env` (static files and config are read via relative paths).

**Security posture**: there is **no login authentication**. The server binds `127.0.0.1` by default (`HOST` in `.env`); setting `HOST=0.0.0.0` exposes all medical data to the LAN without auth. Backups are **plaintext** zip files (no encryption). Never commit `.env` or `.codex/config.toml` (both gitignored; see `.codex/config.example.toml`).

## Essential commands

```bash
cp .env.example .env          # first-time setup (OCR creds optional; see comments in the file)
CGO_ENABLED=1 go build -o labtrace .   # compile (CGO required for sqlite3)
./labtrace                    # start (auto-migrates DB on first run; no preset data seeded)
make build                    # vet + compile with -ldflags "-s -w" and CGO_ENABLED=1
make dev                      # debug mode (GIN_MODE=debug, logs appended to dev.log)
make run                      # release mode (auto-builds if binary missing, logs to labtrace.log)
make stop                     # graceful shutdown via PID file (verifies process identity first)
make clean                    # remove build artifacts/logs in this dir, preserves data/; refuses while running
make clean-cache              # clear the whole Go cache (affects all Go projects)
make test                     # run `go test -v ./...`
make lint                     # run `go vet ./...` + gofmt check
make audit                    # read-only mapping consistency audit (cmd/audit); run after changing matching rules or remapping data
make rebuild                  # clean + build (sequential)
make restart                  # stop + run (sequential)
make help                     # list all targets and resolved HOST/PORT/DB_PATH
```

- Default URL: `http://127.0.0.1:8080`; `HOST`/`PORT` from environment or `.env` (environment wins, default `127.0.0.1`/`8080`)
- No frontend build step — Vue 3, Tailwind CSS 3.4.17, ECharts, pdf.js are **local files** in `web/vendor/` (committed to git); nothing is downloaded at runtime and no CDN is used
- **CGO is mandatory** for `mattn/go-sqlite3`; cross-compilation requires a C cross-compiler
- Windows: use `labtrace.ps1` (same commands, plus `audit`); paths resolve relative to the script directory
- CI: `.github/workflows/ci.yml` (vet/test/JS syntax) + Dependabot — **GitHub only**; the repo is also pushed to Codeup, which has no pipeline, so run `make lint && make test` before pushing there

## Architecture

```
main.go              → entry, route registration (76 /api/v1 routes + GET /api/csrf-token), graceful shutdown
internal/
  config/            → .env parsing (godotenv, env vars win), Config struct
  database/          → sqlite3 open/close (WAL mode, MaxOpenConns=2), idempotent DDL migrations (15 tables), seed.go is a no-op
  models/            → domain structs + APIResponse helpers (Success/Error)
  handlers/          → 18 handler files — thin HTTP layer, call DB or services directly
  services/          → business logic (OCR parse/map/quota, unit convert, ref matching, flag calc, dedup, backup, audit, calc validation, imaging OCR, dict mapping, vendor check)
  middleware/         → CORS + CSRF + rate limiting
web/                 → static frontend (served directly, no bundler)
  index.html         → entry (loads local vendor scripts with ?v=N cache busting)
  vendor/            → Vue 3.5.13, Tailwind 3.4.17, ECharts 5.6.1, pdf.js 3.11.174 (committed; keep license headers)
  js/views/          → 11 view components (dashboard, ocr-import, ocr-mapping-wizard, imaging-mapping-wizard, subjects, test-items, trend, settings, reports, batch_import, batch_import_imaging)
  js/components/     → 6 reusable components (data-table, crud-modal, search-dropdown, subject-selector, sparkline, drilldown-popup)
  css/app.css        → design token system (CSS variables for colors, spacing, shadows)
data/                → runtime: labtrace.db, uploads/, backups/ (all gitignored)
```

**Key patterns:**
- Handlers call `database.DB` (package-level global `*sql.DB`) directly — no repository/DAO layer
- `models.Success(data)` / `models.Error(msg)` are the **only** response helpers; API always returns `{"code": 0|1, "message":"...","data":...}`
- Raw SQL with `?` placeholders everywhere; no ORM
- SQLite WAL mode; `SetMaxOpenConns(2)` — single-writer concurrency, never open concurrent write transactions, and never query the global DB while holding a write transaction
- Migrations run idempotently on boot (`CREATE TABLE IF NOT EXISTS` + `ALTER TABLE` ignoring "column already exists" errors); **no preset data is seeded** — test items, reference intervals etc. are created by the user at runtime
- Frontend: hash-based routing (`#dashboard`, `#ocr`, etc.), Vue 3 components via local `<script>` tags, no webpack/vite/bundler
- Frontend API client: `web/js/api.js` wraps all fetch calls; add new endpoints there first

## Gotchas

- **`.env` is optional**: defaults apply without it. There is **no DB_KEY and no backup encryption** — older docs/scripts claiming AES-256-GCM were wrong; do not reintroduce that claim without implementing it
- **OCR credentials are optional**: server starts without them, but OCR upload fails at runtime; monthly quota (`OCR_QUOTA_MONTHLY`) is enforced
- **Security switches**: `CSRF_ENABLED=false` / `RATE_LIMIT_ENABLED=false` disable protections, `DEV_MODE=true` leaks internal errors — all documented in `.env.example`, none should be set in production
- **`data/` directory is runtime state**: `make clean` preserves it; deleting it destroys all user data
- **Tests**: two test files, both in `internal/services/` (`ocr_parser_test.go`, `dedup_service_test.go`) — run with `go test ./internal/services/`; flag/reference/trend/backup logic has historically been under-tested, add table-driven tests when touching it
- **Frontend routing is hash-based** — no server-side routing for the SPA
- **`GIN_MODE`** is set by Makefile/ps1 targets (debug/release) as an environment variable; putting it in `.env` has no effect
- **Binary named `labtrace`** is gitignored; Go module name is also `labtrace`; `go.mod` requires Go 1.25 (`go 1.25`)
- **`go.sum`** has indirect deps pulled in by Gin's transitive deps (sonic, quic-go, base64x, etc.) — don't prune them
- **CGO_ENABLED=1 is required** — sqlite3 driver (`mattn/go-sqlite3`) uses CGO; `make build` handles this, bare `go build` does not
- **Secrets**: repository history once contained a plaintext cloud token in `.codex/config.toml` and unredacted health details in bugfix docs. Current tree is cleaned/redacted; token rotation and history cleanup are the owner's decision — never paste real tokens or personal health data into docs or commits

## Relevant docs

- `README.md` / `README_eng.md` — project overview, API table, security notes
- `docs/requirements/` — PRD documents
- `docs/bugfix/` — bug fix documentation (redacted 2026-12-31)
- `docs/code-review/` — code review reports and fix records (with status annotations)
- `docs/codeReviewReports/` — older review reports (with status annotations)
