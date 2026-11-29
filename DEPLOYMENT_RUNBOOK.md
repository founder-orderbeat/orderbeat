# Project Quicksilver (TallyFlow Agentic) — Full-Stack Solution Runbook (`EDD-2026-001 v13.27`)

## Architecture & Modules
- `db/migrations/` & `db/seeds/` — PostgreSQL 16+ **35-table schema** (`001` + `002`) with Row-Level Security (`app.current_company_id`) on 33 tenant tables, `quicksilver_app` non-superuser role, and 2-tenant dev seeds (`ACME26`, `SISTERS26`).
- `backend/` — Modular Go API (`:8080`) organized for microservice extraction:
  - `internal/config` — Environment & Gemini/Licensing configuration
  - `internal/db` — `pgxpool` + `WithTenantTx` RLS wrapper + append-only `audit_events`
  - `internal/auth` — Phone OTP + device binding, JWT session verification, shifts, WAL logout guard
  - `internal/licensing` — Hybrid SaaS & On-Prem Ed25519 `.qsl` license verification, seat cap & clock-rollback guard
  - `internal/rules` — Deterministic 150m geofence, GST splits, scheme slabs, FEFO batches & credit gate
  - `internal/ai` — Isolated AI Co-Pilot (Gemini + deterministic fallback), `DRAFT` guardrails, Sync Doctor & credit ledger
  - `internal/httpapi` — Thin HTTP transport & RBAC handlers
- `agent-lan/` — Outbound Go worker polling TallyPrime XML (`:9000`) & syncing outbox/watermarks/DLQ.
- `apps/web/` — Next.js (App Router + TypeScript + Tailwind) hosting **Workspace Login** (`/`), **Web Ops** (`/ops`), and **Web Admin & Licensing** (`/admin`).
- `apps/mobile/` — Expo (React Native + TypeScript) mobile app with 150m GPS perimeter gate, `Shop Closed` camera proof, 72h SQLite WAL outbox, Delivery POD/Van EOD, Manager Pulse, and SaaS/On-Prem server routing.

## Quick Start (macOS)
1. **Apply DB migrations & seeds**:
   ```sh
   createdb quicksilver_dev
   make migrate && make seed
   ```
2. **Run all verification suites**:
   ```sh
   make test-all
   ```
3. **Start local stack (separate terminals)**:
   - `make dev-api` (`:8080`)
   - `make dev-mock-tally` (`:9000`)
   - `make dev-agent`
   - `make dev-web` (`:3000`)
   - `make dev-mobile` (Expo Go / Simulator)

## Dev Login Presets (OTP: `849201`)
- `ACME26` Admin: `+91-98450-44003` (Ananya Iyer)
- `ACME26` Sales Manager: `+91-98450-22001` (Vikram Rao)
- `ACME26` Field Rep: `+91-98450-11204` (Ramesh Kumar)
- `ACME26` Delivery Exec: `+91-98450-33002` (Suresh Babu)
- `SISTERS26` Tenant 2 Admin: `+91-98451-99001` (Kiran Shetty)
