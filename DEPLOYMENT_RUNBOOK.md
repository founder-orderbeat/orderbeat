# OrderBeat — Full-Stack Solution Runbook (`EDD-2026-001 v13.27`)

## Architecture & Modules
- `db/migrations/` & `db/seeds/` — PostgreSQL 16+ **35-table schema** (`001` + `002`) with Row-Level Security (`app.current_company_id`) on 33 tenant tables, `orderbeat_app` non-superuser role, and 2-tenant dev seeds (`ACME26`, `SISTERS26`).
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

### Two database logins
| Login | Used by | Can do |
|---|---|---|
| `orderbeat_app` | the running API (`DATABASE_URL` in `~/.orderbeat.env`) | read and write rows only; always held to row-level security |
| `orderbeat_owner` | you, for migrations and admin SQL | owns every table: create, alter, drop |

Never run migrations as `orderbeat_app`. A table's owner is exempt from row-level security unless it is forced, so tables created by the app's login would let the app see every company's data. (Production was moved to this two-login setup in Dec 2026, and `025_force_rls.sql` forces RLS as a second safety net.)

The owner password is in `~/.orderbeat-owner.env` (`OWNER_PW=...`, readable only by `ubuntu`). Keep a copy in a password manager; it is the only record. To reset it:
```sh
OWNER_PW="$(openssl rand -hex 24)"; umask 077; echo "OWNER_PW=$OWNER_PW" > ~/.orderbeat-owner.env
psql "$APP_DB_URL" -v pw="$OWNER_PW" -c "ALTER ROLE orderbeat_owner PASSWORD :'pw';"
```

### Set up the database addresses (each new terminal session)
```sh
cd ~/orderbeat
APP_DB_URL="$(grep '^DATABASE_URL=' ~/.orderbeat.env | cut -d= -f2- | tr -d '"'"'"'')"
source ~/.orderbeat-owner.env
OWNER_DB_URL="$(echo "$APP_DB_URL" | sed "s#//orderbeat_app:[^@]*@#//orderbeat_owner:$OWNER_PW@#")"
export APP_DB_URL OWNER_DB_URL
psql "$OWNER_DB_URL" -c 'select current_user;'    # must print orderbeat_owner
```
If it still prints `orderbeat_app`, the address did not start with `postgres://orderbeat_app:...@`; write `OWNER_DB_URL` by hand (same host, port, database and options; user `orderbeat_owner`, password from `~/.orderbeat-owner.env`).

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
       EXISTS (SELECT 1 FROM platform_feature_flags WHERE flag_key='team_chat') AS "014_present";
SELECT count(*) FILTER (WHERE relrowsecurity) AS rls_on, count(*) FILTER (WHERE relforcerowsecurity) AS rls_forced
FROM pg_class WHERE relkind = 'r' AND relnamespace = 'public'::regnamespace;   -- 025: rls_forced = rls_on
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
New migrations must end with the usual RLS block (`ENABLE ROW LEVEL SECURITY`, policy on `app.current_company_id`, `GRANT ... TO orderbeat_app`), and should be added to `make migrate` in the `Makefile`. Re-run `025_force_rls.sql` after adding tables.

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

## Tally agent (agent-lan)
Outside `AGENT_DEV=1` the agent requires `CLOUD_API_URL` (https), `COMPANY_ID`, `AGENT_LAN_TOKEN` (generated in Admin), `TALLY_COMPANY_NAME` and `TALLY_COMPANY_GUID`. Build release binaries with the TDL signing public key baked in:
```sh
cd agent-lan && GOOS=windows GOARCH=amd64 go build -ldflags "-X main.embeddedTDLPublicKeyB64=$LICENSE_PUBLIC_KEY_B64" -o ../dist/agent-lan.exe .
```
