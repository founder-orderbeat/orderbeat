#!/usr/bin/env bash
# End-to-end tests: a throwaway database, the real API and Tally connector,
# a fake Tally, and (with --browser) the web app in a real browser.
#
#   ./scripts/e2e.sh              API tests: access rules, companies kept apart, business flows, Tally
#   ./scripts/e2e.sh --browser    also the browser tests (Playwright; first run installs Chromium)
#   ./scripts/e2e.sh -run Access  only tests whose name matches (go test -run)
#
# Output: .verify/e2e.log (full), .verify/access-report.txt (access findings),
# .verify/api.log, .verify/agent-lan.log, .verify/playwright/ (browser report).
# Needs Go, a local PostgreSQL 16 you can create databases on, and Node for --browser.
set -uo pipefail
cd "$(dirname "$0")/.."
mkdir -p .verify
BROWSER=0
RUN=""
while [ $# -gt 0 ]; do
  case "$1" in
    --browser) BROWSER=1 ;;
    -run) RUN="$2"; shift ;;
    -h|--help) sed -n 2,13p "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done

PSQL="${PSQL:-$(command -v psql || echo /opt/homebrew/opt/postgresql@16/bin/psql)}"
PGHOST="${PGHOST:-127.0.0.1}"
DB="${E2E_DB:-orderbeat_e2e}"
PORT="${E2E_PORT:-18080}"
WEB_PORT="${E2E_WEB_PORT:-3100}"
API="http://127.0.0.1:$PORT"
export PGOPTIONS="-c client_min_messages=warning"
step() { printf '\n=== %s ===\n' "$*"; }
PIDS=()
# Stops whatever listens on our test ports. A web server left over from an
# interrupted run serves an old build, and every page then fails to load its code.
free_port() {
  local pids
  pids="$(lsof -ti "tcp:$1" -sTCP:LISTEN 2>/dev/null || true)"
  [ -n "$pids" ] && { echo "  stopping a leftover server on port $1"; kill $pids 2>/dev/null; sleep 1; }
  return 0
}
cleanup() {
  for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill "$p" 2>/dev/null; done
  free_port "$PORT" >/dev/null; free_port "$WEB_PORT" >/dev/null
  if [ -f .verify/next-env.d.ts.orig ]; then mv .verify/next-env.d.ts.orig apps/web/next-env.d.ts; rm -rf apps/web/.next-e2e; fi
}
trap cleanup EXIT
free_port "$PORT"
free_port "$WEB_PORT"

step "fresh database $DB"
"$PSQL" -h "$PGHOST" -d postgres -v ON_ERROR_STOP=1 -q -c "DROP DATABASE IF EXISTS $DB WITH (FORCE);" -c "CREATE DATABASE $DB;" || exit 1
for f in db/migrations/*.sql db/seeds/*.sql; do
  "$PSQL" -h "$PGHOST" -d "$DB" -v ON_ERROR_STOP=1 -q -f "$f" >/dev/null || { echo "FAILED migration $f"; exit 1; }
done
# The API connects as its own test login: not a superuser, no BYPASSRLS, not
# the table owner, with orderbeat_app's table rights. So the company separation
# (row-level security) is enforced as in production, whatever your local
# orderbeat_app login looks like.
"$PSQL" -h "$PGHOST" -d postgres -v ON_ERROR_STOP=1 -q <<'SQL' || exit 1
DO $$ BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'orderbeat_e2e_api') THEN
    CREATE ROLE orderbeat_e2e_api LOGIN PASSWORD 'orderbeat_e2e_pw';
  END IF;
END $$;
ALTER ROLE orderbeat_e2e_api LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE INHERIT PASSWORD 'orderbeat_e2e_pw';
GRANT orderbeat_app TO orderbeat_e2e_api;
SQL
rls="$("$PSQL" -h "$PGHOST" -d "$DB" -At -c "SET ROLE orderbeat_e2e_api; SELECT row_security_active('users');" | tail -1)"
[ "$rls" = t ] || { echo "the test login is not held to row-level security in $DB (got '$rls')"; exit 1; }

step "build API and Tally connector"
go build -o .verify/orderbeat-api ./backend || exit 1
go build -o .verify/agent-lan ./agent-lan || exit 1

step "start API on :$PORT"
rand() { LC_ALL=C tr -dc 'a-zA-Z0-9' </dev/urandom | head -c 40; }
APP_ENV=test PORT="$PORT" \
  DATABASE_URL="postgres://orderbeat_e2e_api:orderbeat_e2e_pw@$PGHOST:5432/$DB?sslmode=disable" \
  JWT_SECRET="$(rand)" AGENT_LAN_TOKEN="$(rand)" AUTH_RATE_LIMIT_PER_MIN=100000 \
  EINVOICE_API_URL="http://127.0.0.1:18299" MEDIA_DIR="$PWD/.verify/media" PUBLIC_WEB_URL="http://127.0.0.1:$WEB_PORT" \
  CORS_ALLOWED_ORIGINS="http://127.0.0.1:$WEB_PORT,http://localhost:$WEB_PORT" \
  ./.verify/orderbeat-api > .verify/api.log 2>&1 &
PIDS+=($!)
for _ in $(seq 1 60); do curl -fsS "$API/readyz" >/dev/null 2>&1 && break; sleep 1; done
curl -fsS "$API/readyz" >/dev/null || { echo "API did not start; see .verify/api.log"; tail -20 .verify/api.log; exit 1; }

FAIL=0
step "API end-to-end tests"
E2E_API_URL="$API" E2E_AGENT_BIN="$PWD/.verify/agent-lan" E2E_REPORT_DIR="$PWD/.verify" \
  go test -tags e2e -count=1 -v -timeout 15m ${RUN:+-run "$RUN"} ./e2e/ > .verify/e2e.log 2>&1 || FAIL=1
grep -E "^(=== RUN|--- (PASS|FAIL|SKIP)|PASS|FAIL|ok|panic)" .verify/e2e.log | grep -v "=== RUN" | sed 's/^/  /'
grep -E "^\s+\S+_test.go:[0-9]+:" .verify/e2e.log | head -60
[ -s .verify/access-report.txt ] && echo "  access rules: .verify/access-report.txt (known gaps: .verify/access-gaps.txt)"

if [ "$BROWSER" = 1 ]; then
  step "browser tests"
  (cd apps/web && [ -d node_modules/@playwright/test ] || npm install --no-save @playwright/test@1 >/dev/null) || FAIL=1
  deps=""; [ "$(uname)" = Linux ] && deps="--with-deps"
  (cd apps/web && npx playwright install $deps chromium >/dev/null) || FAIL=1
  # `next build` rewrites next-env.d.ts to point at its own folder; put it back after.
  rm -rf apps/web/.next-e2e
  cp apps/web/next-env.d.ts .verify/next-env.d.ts.orig
  (cd apps/web && export NEXT_DIST_DIR=.next-e2e && NEXT_PUBLIC_API_URL="$API" NEXT_PUBLIC_ENABLE_SANDBOX=true npx next build > ../../.verify/web-build.log 2>&1 \
     && NEXT_PUBLIC_API_URL="$API" npx next start -p "$WEB_PORT" > ../../.verify/web.log 2>&1) &
  PIDS+=($!)
  for _ in $(seq 1 180); do curl -fsS "http://127.0.0.1:$WEB_PORT" >/dev/null 2>&1 && break; sleep 1; done
  (cd apps/web && E2E_WEB_URL="http://127.0.0.1:$WEB_PORT" E2E_API_URL="$API" \
     npx playwright test -c e2e/playwright.config.ts) || FAIL=1
fi

echo
if [ $FAIL = 0 ]; then echo "E2E RESULT: PASS"; else echo "E2E RESULT: FAIL (details: .verify/e2e.log)"; fi
exit $FAIL
