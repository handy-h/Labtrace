# LabTrace — Personal Longitudinal Lab Test Data Platform

A professional data governance platform for managing personal lab test records across multiple healthcare providers.

## Core Features

- **Batch Digitalization of Lab Reports** — Upload images/PDFs; unified OCR recognition via Alibaba Cloud with progressive parsing
- **OCR Confidence Verification** — Three-tier visual feedback (high/medium/low); mandatory manual confirmation for low-confidence items
- **Immersive Comparison View** — Side-by-side layout with synchronized scrolling on the original image and data grid on the right, plus OCR mapping wizard
- **Longitudinal Health Trend Analysis** — Multi-source merged line charts, dynamic reference bands, and drill-down data exploration
- **Dynamic Biological Reference Range Matching** — Automatic matching based on subject's gender and age at sampling date
- **Unit Standardization Engine** — Pre-configured conversion matrix with safety valve validation
- **Calculated Cross-Check** — Pre-validation before database insertion (e.g., Total Protein = Albumin + Globulin)
- **Imaging Report Management** — Upload imaging report images/PDFs, OCR recognition, mapping wizard for field extraction
- **Batch Import** — Upload multiple lab/imaging reports at once with bulk OCR recognition and ingestion
- **Data Privacy** — Local SQLite storage, bound to loopback by default; backups are **plaintext** zip files (not encrypted) — store them accordingly

## Technology Stack

| Layer | Technology |
|-------|------------|
| Backend | Go 1.25 + Gin v1.12 |
| Database | SQLite3 (WAL mode) |
| Frontend | Vue 3 + Tailwind CSS (local vendor files, no CDN, no build step) |
| Charts | ECharts 5 |
| OCR | Alibaba Cloud OCR Unified Recognition API |
| Security | Loopback binding + CSRF protection + rate limiting (no login auth; see security notes) |

## Quick Start

### 1. Prerequisites

- Go 1.25+
- Modern browser (Chromium-based, resolution ≥1024px)

### 2. Configuration

```bash
cp .env.example .env
# Edit .env and fill in Alibaba Cloud OCR credentials (optional); see .env.example for HOST/PORT etc.
```

### 3. Build and Run

```bash
# Option 1: Using Makefile (recommended)
make build     # Build the binary
make dev       # Development mode (verbose logging, output to dev.log)
make run       # Production mode

# Option 2: Direct compilation (CGO is required)
CGO_ENABLED=1 go build -o labtrace .
./labtrace
```

> **Note**: The Makefile relies on bash and Linux utilities. On Windows, use the PowerShell script `.\labtrace.ps1` instead.

The service listens on `http://127.0.0.1:8080` (this machine only) by default.

> **Security warning**: this app has **no login authentication**. With the default loopback binding only this machine can reach it; setting `HOST=0.0.0.0` in `.env` lets any device on the LAN read/write all medical data without authentication. Do not change it unless you have outer protection (reverse-proxy auth, firewall).
>
> **Deployment shape**: not a single-file program — the binary must run alongside the `web/` directory and `.env` (static files and config are read via relative paths).

### 4. Makefile Commands

| Command | Description |
|---------|-------------|
| `make build` | Compile the executable binary |
| `make dev` | Run in development mode (verbose logs, output to dev.log) |
| `make run` | Run in production mode (minimal logs) |
| `make stop` | Graceful shutdown |
| `make test` | Run unit tests |
| `make lint` | Static code check (go vet) |
| `make clean` | Clean build artifacts and logs in this directory (preserves data/; refuses while running) |
| `make clean-cache` | Clean the whole Go cache (affects all Go projects) |
| `make audit` | Mapping consistency audit (read-only; run after changing matching rules) |
| `make rebuild` | Clean then build |
| `make restart` | Stop then start |

### 5. First Launch

On the first startup the system automatically creates the database schema and indexes, but does **not** insert any preset data. All test items, reference intervals, unit conversions, and calculation rules must be created or imported manually through the UI.

## Project Structure

```
LabTrace/
├── main.go                          # Entry point, route registration
├── Makefile                         # Build scripts (build/dev/run/stop/clean)
├── internal/
│   ├── config/config.go             # Configuration loading
│   ├── database/
│   │   ├── db.go                    # SQLite connection management
│   │   ├── migrations.go            # DDL migrations (15 tables)
│   │   └── seed.go                  # No-op: no preset data is seeded
│   ├── models/
│   │   ├── models.go                # Data model definitions
│   │   └── imaging.go               # Imaging report data models
│   ├── handlers/                    # HTTP handlers
│   │   ├── ping.go                  # Health check
│   │   ├── subject.go               # Subject & hospital CRUD
│   │   ├── testitem.go              # Test items, aliases & reference intervals CRUD
│   │   ├── unit.go                  # Unit conversion CRUD
│   │   ├── calc.go                  # Calculated cross-check rules CRUD
│   │   ├── ocr.go                   # OCR upload & recognition
│   │   ├── ocr_quota.go             # OCR quota query/update + re-OCR
│   │   ├── ocr_wg.go                # OCR background goroutine wait group (graceful shutdown)
│   │   ├── report.go                # Lab report CRUD / verification / ingestion
│   │   ├── imaging.go               # Imaging report CRUD / OCR / mapping / ingestion
│   │   ├── rule.go                  # Hospital parsing rules & mapping templates CRUD
│   │   ├── helpers.go               # Common helper functions (param parsing, etc.)
│   │   ├── trend.go                 # Trend data queries
│   │   ├── dashboard.go             # Dashboard statistics & anomaly filtering
│   │   ├── batch_import.go          # Lab report batch import
│   │   ├── batch_import_imaging.go  # Imaging report batch import
│   │   ├── backup.go                # Backup export & import
│   │   └── audit.go                 # Audit log queries
│   ├── services/                    # Business logic layer
│   │   ├── ocr_service.go           # Alibaba Cloud OCR integration
│   │   ├── ocr_parser.go            # OCR result parsing
│   │   ├── ocr_mapping.go           # OCR field mapping
│   │   ├── ocr_quota.go             # OCR quota management
│   │   ├── imaging_ocr_service.go   # Imaging report OCR processing
│   │   ├── unit_service.go          # Unit conversion engine
│   │   ├── reference_service.go     # Dynamic reference range matching
│   │   ├── flag_service.go          # Flag calculation
│   │   ├── calc_service.go          # Calculated cross-check
│   │   ├── dict_service.go          # Data dictionary mapping
│   │   ├── testitem_service.go      # Test item service (Backfill, etc.)
│   │   ├── trend_service.go         # Trend data aggregation
│   │   ├── dedup_service.go         # Content-fingerprint dedup
│   │   ├── vendor_service.go        # Frontend vendor check (local files, no runtime download)
│   │   ├── backup_service.go        # Plaintext zip backup export/restore
│   │   └── audit_service.go         # Audit log service
│   └── middleware/                  # CORS + CSRF + rate-limit middleware
├── web/                             # Frontend (local vendor libs, no build step, no CDN)
│   ├── vendor/                      # Vue/ECharts/pdf.js/Tailwind local files (committed)
│   ├── index.html                   # Entry HTML
│   ├── css/app.css                  # Global styles & design system
│   └── js/
│       ├── app.js                   # Vue 3 app entry & router
│       ├── api.js                   # API request wrapper
│       ├── utils.js                 # Utility functions
│       ├── views/                   # 11 view components
│       │   ├── dashboard.js         # Dashboard
│       │   ├── ocr-import.js        # OCR upload & comparison view
│       │   ├── ocr-mapping-wizard.js# Lab report OCR mapping wizard
│       │   ├── imaging-mapping-wizard.js # Imaging report OCR mapping wizard
│       │   ├── batch_import.js      # Lab report batch import
│       │   ├── batch_import_imaging.js   # Imaging report batch import
│       │   ├── reports.js           # Ingested report management
│       │   ├── subjects.js          # Subject management
│       │   ├── test-items.js        # Test item library
│       │   ├── trend.js             # Trend analysis
│       │   └── settings.js          # Settings
│       └── components/              # 6 reusable components
│           ├── data-table.js        # Data table
│           ├── crud-modal.js        # CRUD modal
│           ├── search-dropdown.js   # Search dropdown
│           ├── subject-selector.js  # Subject selector
│           ├── sparkline.js         # Sparkline chart
│           └── drilldown-popup.js   # Drill-down popup
├── data/                            # Runtime data directory (gitignored)
│   ├── labtrace.db                  # SQLite database
│   └── uploads/                     # Uploaded files
├── docs/                            # Documentation
│   ├── requirements/                # Requirements & mockups
│   ├── bugfix/                      # Bug fix records
│   └── code-review/                 # Code review & fix records
```

## API Overview

Base path: `/api/v1`. Unified response format: `{"code":0,"message":"ok","data":...}`

| Module | Endpoints | Description |
|--------|-----------|-------------|
| Subjects | 5 | CRUD + search |
| Hospitals | 4 | CRUD |
| Test Items | 4 | CRUD + category filtering |
| Aliases | 3 | List / create / delete |
| Reference Intervals | 4 | CRUD |
| Unit Conversion | 4 | CRUD + safety valve validation |
| Calculated Rules | 4 | CRUD |
| OCR / Lab Reports | 12 | Upload / recognize / verify / ingest / re-OCR / blocks / mapping / image |
| OCR Quota | 2 | Query / update monthly usage |
| Imaging Reports | 13 | Types / exam items / upload / recognize / verify / ingest / re-OCR / mapping |
| Batch Import (Lab) | 2 | Batch upload / batch confirm ingestion |
| Batch Import (Imaging) | 2 | Batch upload / batch confirm ingestion |
| Hospital Rules | 4 | CRUD |
| Hospital Mapping Templates | 4 | Lab / imaging template query & save |
| Trend Analysis | 1 | Data query |
| Dashboard | 2 | Statistics & anomaly list |
| Backup | 4 | Export / import / list / delete |
| Audit Log | 1 | Query |
| Health Check | 1 | /ping |

76 endpoints under `/api/v1` in total, plus `GET /api/csrf-token` for the CSRF token.

## OCR Configuration

Uses Alibaba Cloud OCR Unified Recognition API (`RecognizeGeneral`). Configure in `.env`:

```
ALI_ACCESS_KEY_ID=yourAccessKeyID
ALI_ACCESS_KEY_SECRET=yourAccessKeySecret
OCR_QUOTA_MONTHLY=500    # Optional: monthly API call limit
```

**OCR Quota Management**: The system tracks monthly OCR API calls and blocks calls beyond the `OCR_QUOTA_MONTHLY` limit. View usage and manually calibrate on the Settings page.

Reference: https://help.aliyun.com/zh/ocr/product-overview/ocr-unified-identification/

## UI Views

Main UI (11 view components):
1. **Dashboard** — Stat cards, anomaly filtering, summary table
2. **OCR Upload (Lab)** — File upload + immersive comparison view (synchronized original image + data grid) + mapping wizard
3. **OCR Upload (Imaging)** — Imaging report upload + OCR recognition + imaging mapping wizard
4. **Batch Import** — Multi-file bulk upload, OCR recognition and one-click ingestion (lab & imaging)
5. **Subject Management** — List + detail panel + auto age calculation
6. **Test Item Library** — Standard items + alias mapping + reference ranges + unit conversion + calculated rules
7. **Trend Analysis** — ECharts line charts + dynamic reference bands + drill-down
8. **Settings** — Backup & restore, OCR quota, audit log

## Design System

A unified frontend design system (CSS variables in `web/css/app.css`) includes:
- Color system (primary, semantic, neutral)
- Spacing / shadow / border-radius variables
- Reusable component styles (data table, modal, search input, etc.)

## Security & Privacy Notes

- **No login authentication**: bound to `127.0.0.1` by default. Read the warning above before setting `HOST=0.0.0.0`.
- **Backups are not encrypted**: exported zips contain the full database and uploads in plaintext; guard them like the medical data they are.
- **Secrets stay out of git**: `.env`, `.codex/config.toml` and similar files are gitignored. The repository history once contained a local tool config with a real token and unredacted fix documents; that token must be rotated server-side, and history cleanup is the owner's decision.
- **CI**: `.github/workflows/ci.yml` (go vet/test + JS syntax check) and Dependabot only run on GitHub. This repo is also pushed to Codeup, which has no equivalent pipeline — run `make lint && make test` locally before pushing.

## License

MIT License

Copyright (c) 2026 handy-h

Third-party frontend libraries (`web/vendor/`, each retaining its own license notice): Vue 3.5.13 (MIT), Tailwind CSS 3.4.17 (MIT), ECharts 5.6.1 (Apache-2.0), pdf.js 3.11.174 (Apache-2.0).

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.