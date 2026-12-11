# OrderBeat — Full-Stack Solution Runbook (`EDD-2026-001 v13.27`)

## Architecture & Modules
- `db/migrations/` & `db/seeds/` — PostgreSQL 16+ **35-table schema** (`001` + `002`) with Row-Level Security (`app.current_company_id`) on 33 tenant tables, `orderbeat_app` non-superuser role (development; production logins are described under "Production server" below), and 2-tenant dev seeds (`ACME26`, `SISTERS26`).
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
   createdb orderbeat_dev
   make migrate && make seed
   ```
2. **Run all verification suites** (uses a separate `orderbeat_test` database, so your dev data is untouched):
   ```sh
   ./scripts/verify.sh
   ```
3. **Start local stack (separate terminals)**:
   - `make dev-api` (`:8080`)
   - `make dev-mock-tally` (`:9000`)
   - `make dev-agent`
   - `make dev-web` (`:3000`), or `make dev-web-proxy` to serve the API through `localhost:3000` for embedded browsers
   - `make dev-mobile` (Expo Go / Simulator)

## Dev Login Presets (OTP: `849201`)
- `ACME26` Admin: `+91-98450-44003` (Ananya Iyer)
- `ACME26` Sales Manager: `+91-98450-22001` (Vikram Rao)
- `ACME26` Field Rep: `+91-98450-11204` (Ramesh Kumar)
- `ACME26` Delivery Exec: `+91-98450-33002` (Suresh Babu)
- `SISTERS26` Tenant 2 Admin: `+91-98451-99001` (Kiran Shetty)

## Production configuration (required)
The API refuses to start outside `APP_ENV=dev` unless these are set: `JWT_SECRET` (32+ chars), `AGENT_LAN_TOKEN` (not the dev token), `LICENSE_PUBLIC_KEY_B64`, `LICENSE_PRIVATE_KEY_B64`, `SECRETS_ENCRYPTION_KEY` (`openssl rand -base64 32`). Also set `MEDIA_S3_BUCKET`, `TRUST_PROXY_HEADERS=true` behind a proxy, and `WEBAUTHN_RP_ID` / `WEBAUTHN_ORIGINS` for passkeys. See `docs/AWS_Deployment_Guide.md`.

## Production server: database logins, migrations and deploys

These steps are for the EC2 server (`~/orderbeat`, API in Docker, settings in `~/.orderbeat.env`).

### Upgrade in one step
```sh
cd ~/orderbeat && git pull && ./scripts/upgrade-server.sh
```
It checks both database logins, pulls, builds the new image (the running API is untouched if the build fails), applies the migrations not yet recorded in `schema_migrations` as `orderbeat_owner`, swaps the container and waits for `/readyz`. If the new API does not come up it starts the previous image again. `--status` shows the commit and pending migrations without changing anything. The first run records 001–025 as already applied. The sections below are the same steps by hand.

### Three database logins
| Login | Used by | Can do |
|---|---|---|
| `orderbeat_app` | **admin only**: creating logins, emergencies. It is the RDS master account (member of `rds_superuser`), so row-level security does **not** apply to it. Never put it in `DATABASE_URL`. | everything |
| `orderbeat_owner` | you, for migrations and admin SQL | owns every table: create, alter, drop |
| `orderbeat_api` | the running API (`DATABASE_URL` in `~/.orderbeat.env`) | read and write rows only; always held to row-level security |

Why: row-level security (each company sees only its own rows) does not apply to a table's owner or to the RDS master. Until Dec 2026 production ran the API as the master account, so the database did not separate companies at all. A table created by any login other than `orderbeat_owner` must be handed to it (`ALTER TABLE ... OWNER TO orderbeat_owner`).

Passwords live in files readable only by `ubuntu`; keep copies in a password manager:
- `~/.orderbeat-owner.env` (`OWNER_PW=...`)
- `~/.orderbeat-api.env` (`API_PW=...`)
- `~/.orderbeat-master.env` (`MASTER_DB_URL=...`). Create it once from the pre-switch backup: `grep '^DATABASE_URL=' ~/.orderbeat.env.bak-2026-12-08 | sed 's/^DATABASE_URL=/MASTER_DB_URL=/' > ~/.orderbeat-master.env && chmod 600 ~/.orderbeat-master.env`

New logins are made with the master account; table rights with the owner:
```sh
# reset the owner or API password (as master)
psql "$MASTER_DB_URL" -v pw="$(openssl rand -hex 24)" -c "ALTER ROLE orderbeat_api PASSWORD :'pw';"   # then update the env files
```
`orderbeat_api` gets rights on future tables automatically (`ALTER DEFAULT PRIVILEGES FOR ROLE orderbeat_owner ...`), as long as migrations run as `orderbeat_owner`.

### Set up the database addresses (each new terminal session)
```sh
cd ~/orderbeat
API_DB_URL="$(grep '^DATABASE_URL=' ~/.orderbeat.env | cut -d= -f2- | tr -d '"'"'"'')"
source ~/.orderbeat-owner.env; source ~/.orderbeat-master.env
OWNER_DB_URL="$(echo "$API_DB_URL" | sed "s#//orderbeat_api:[^@]*@#//orderbeat_owner:$OWNER_PW@#")"
export API_DB_URL OWNER_DB_URL MASTER_DB_URL
psql "$OWNER_DB_URL" -c 'select current_user;'    # must print orderbeat_owner
psql "$API_DB_URL" -c "select current_user, row_security_active('users');"   # orderbeat_api | t
```
The API checks this itself at start-up: if its login is not held to row-level security on any table, it stops with `database login ... is not held to row-level security` in `docker logs` instead of serving.

If the first check prints another name, write `OWNER_DB_URL` by hand (same host, port, database and options; user `orderbeat_owner`, password from `~/.orderbeat-owner.env`). If the second prints `f`, the API is not held to the company rules: stop and fix that before anything else.

### Which migrations are applied
There is no migrations table yet. Each migration creates a table you can look for:
```sh
psql "$OWNER_DB_URL" <<'SQL'
SELECT m.mig, m.marker, (to_regclass(m.marker) IS NOT NULL) AS present
FROM (VALUES ('006','tcp_builds'),('008','support_access_requests'),('009','demo_requests'),
             ('010','demo_lead_activities'),('011','license_extension_requests'),('012','sales_targets'),
             ('013','custom_forms'),('016','platform_settings'),('017','webauthn_sessions'),
             ('018','voucher_series'),('019','item_units'),('022','price_lists'),
             ('023','reorder_links'),('024','tdl_sync_runs')) AS m(mig, marker)
ORDER BY 1;
SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='users' AND column_name='manager_user_id') AS "015_present",
       EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='companies' AND column_name='is_demo') AS "026_present",
       EXISTS (SELECT 1 FROM platform_feature_flags WHERE flag_key='team_chat') AS "014_present";
SELECT tableowner, count(*) FROM pg_tables WHERE schemaname = 'public' GROUP BY 1;   -- all should be orderbeat_owner
SQL
```
(020 and 021 only add columns; they go with 019 and 022.)

### Apply migrations
Run the missing ones in order, as the owner. They are written to be safe to re-run. A few `NOTICE: policy ... does not exist, skipping` lines are normal; only `ERROR` lines matter.
```sh
cd ~/orderbeat && git pull
for f in db/migrations/0{16,17,18}_*.sql; do        # example: the ones that are missing
  echo "== $f"; psql "$OWNER_DB_URL" -v ON_ERROR_STOP=1 -q -f "$f" || break
done
```
New migrations must end with the usual RLS block (`ENABLE ROW LEVEL SECURITY`, policy on `app.current_company_id`, `GRANT ... TO orderbeat_app`), and should be added to `make migrate` in the `Makefile`. Run them as `orderbeat_owner` so new tables belong to it and `orderbeat_api` gets access automatically; check ownership with the query above.

### Build and deploy the API
The server has under 1 GB of RAM; a 4 GB swap file (in `/etc/fstab`) is needed for the Go build. Check with `free -h`; to add it again:
```sh
sudo fallocate -l 4G /swapfile && sudo chmod 600 /swapfile && sudo mkswap /swapfile && sudo swapon /swapfile
echo '/swapfile none swap sw 0 0' | sudo tee -a /etc/fstab
```
Deploy (migrations first, then the container):
```sh
cd ~/orderbeat && git pull
docker build -t orderbeat-api .                     # if the compiler is "killed", add -p 1 to go build in the Dockerfile
# apply any new migrations (above)
docker stop orderbeat-api && docker rm orderbeat-api
docker run -d --name orderbeat-api --restart unless-stopped \
  --env-file ~/.orderbeat.env -p 127.0.0.1:8080:8080 orderbeat-api
docker logs -f orderbeat-api                        # wait for "OrderBeat listening on :8080"
```
After a deploy, check the logs for `relation ... does not exist` (a missing migration) or `permission denied` / `row-level security` (code reading data without a company), then sign in and open orders, customers and Sync Center. To roll back, run the previous image ID from `docker images` the same way.

### Demo workspace for prospects
Migration 026 adds `companies.is_demo`. The demo is a sample distributor (workspace `DEMO`, "Sunrise Distributors (Demo)") with 6 people, 24 Pune shops, 14 items with units, and about a month of visits, orders, invoices and payments.

- **Create or refresh it:** sign in as super-admin, open Onboard tenants, press **Reset demo**. The first press creates it. Same thing from the server: `curl -X POST -H "Authorization: Bearer $TOKEN" https://<api>/v1/super-admin/demo/reset`.
- **Nightly:** once it exists, the API wipes and rebuilds it every night after 3:00 AM IST, with dates moved up to the current day. Visitors are signed out then.
- **How prospects get in:** the sign-in page links to **Try the demo** (`/sandbox`). In production that page lists only the demo people; one click signs in, with no SMS code. It works only for a company marked `is_demo`.
- **What the demo refuses:** adding or changing users, revoking devices, licences, passkeys, Tally add-on settings, history import, photo and file uploads. Demo phone numbers (`+91-00000-…`) never get an SMS. Nothing reaches Tally (no connector is linked). The demo has 200 AI credits, refilled by each reset.
- **To switch it off:** `UPDATE companies SET is_demo = FALSE WHERE workspace_code = 'DEMO';` as the owner. The page then says the demo is not open and the nightly rebuild stops. Delete the company to remove the data.

### Customer, item, order and payment fields (migration 027)
Migration 027 adds columns only (no new tables), so it needs no RLS block: customer address lines, PIN, contact person, second phone, email, PAN and GST registration type (filled in from the GSTIN for existing customers); item MRP, barcode, brand and reorder level; order deliver-by date, note and customer PO; payment cheque number, date, bank and UPI/NEFT reference. `upgrade-server.sh` applies it like any other.

What reaches Tally: the customer's address, PIN, email, contact, PAN and registration type go to the ledger; order and payment details go in the voucher narration. Both the LAN agent and the TDL add-on send them. The add-on needs version **13.29.0**: build the TCP from `tdl/orderbeat_sync.tdl` and upload it in Super-Admin OTA. Older add-ons keep working but skip the new ledger fields and the narration. MRP, cost, barcode, brand and reorder level stay in OrderBeat.

The API now checks GST input: GSTIN shape and that its first two digits match the customer's state, PAN, PIN, HSN (4, 6 or 8 digits), GST rate 0–40%. A new customer with no state takes it from the GSTIN, else from the business's own state (it used to be fixed to Karnataka). An item sent with GST 0% stays 0% (it used to become 18%) and goes to Tally as Exempt.

## End-to-end tests
`./scripts/e2e.sh` builds a throwaway database (`orderbeat_e2e`) and runs the real API and Tally connector against it, with a fake Tally in the tests. `./scripts/e2e.sh --browser` adds the web app in Chromium (desktop and phone size). On GitHub the `e2e` job runs this on every push to main; its reports are kept as the `e2e-reports` artifact.

What it checks:
- **Access rules:** every API route, called as every company role, every platform role and an anonymous visitor, against the table in `e2e/access_rules_test.go`. A new route without a rule fails the run. Known differences awaiting a decision are listed in `.verify/access-gaps.txt` without failing.
- **Companies kept apart:** a second company cannot read, change, approve, cancel or order against the first one's records; edited or unsigned sign-in tokens are refused; a connector key works only for its own company.
- **Business flows:** customers and items (with Case/Box/Pcs units), order totals and GST, retries, geofence, credit-limit approval, reps seeing only their own orders, payments, delivery, returns, cancelling, shifts, routes, targets, expenses, chat, forms, reorder links, suspending users, refresh and sign-out, reports, and the demo workspace.
- **Tally:** the real connector syncs customers, items and orders into the fake Tally, a Tally refusal shows up as a failed voucher with Tally's reason, and a customer made in Tally comes back into OrderBeat. The connector protocol and the Tally add-on's calls are replayed step by step.

Each run makes its own companies (`E2E<run>A/B/C`, `PW<run>`), so runs never depend on each other. Results: `.verify/e2e.log`, `.verify/access-report.txt`, `.verify/api.log`, `.verify/agent-lan.log`, `.verify/playwright/`.

## Tally agent (agent-lan)
Outside `AGENT_DEV=1` the agent requires `CLOUD_API_URL` (https), `COMPANY_ID`, `AGENT_LAN_TOKEN` (generated in Admin), `TALLY_COMPANY_NAME` and `TALLY_COMPANY_GUID`. Build release binaries with the TDL signing public key baked in:
```sh
cd agent-lan && GOOS=windows GOARCH=amd64 go build -ldflags "-X main.embeddedTDLPublicKeyB64=$LICENSE_PUBLIC_KEY_B64" -o ../dist/agent-lan.exe .
```
