#!/usr/bin/env bash
# Upgrade the OrderBeat API on the production server (EC2, ~/orderbeat).
#
#   ./scripts/upgrade-server.sh            pull, build, migrate, swap the container, check health
#   ./scripts/upgrade-server.sh --status   show the commit and the migrations not yet applied; change nothing
#   ./scripts/upgrade-server.sh --no-pull  use the code already checked out
#
# Order: the new image is built before anything changes, so a failed build
# leaves the running API alone. Migrations run as orderbeat_owner and are
# recorded in schema_migrations. If the new container does not become ready,
# the previous image is started again (migrations are additive and stay).
#
# Needs ~/.orderbeat.env (DATABASE_URL for orderbeat_api) and
# ~/.orderbeat-owner.env (OWNER_PW). The web app deploys itself from GitHub
# (Amplify) when main is pushed; the phone app is built separately.
set -euo pipefail

cd "$(dirname "$0")/.."
NAME=orderbeat-api
ENV_FILE="$HOME/.orderbeat.env"
OWNER_FILE="$HOME/.orderbeat-owner.env"
BASELINE=025   # production had 001-025 applied when schema_migrations was introduced
MODE=upgrade
PULL=1
for a in "$@"; do
  case "$a" in
    --status) MODE=status ;;
    --no-pull) PULL=0 ;;
    -h|--help) sed -n 2,17p "$0"; exit 0 ;;
    *) echo "unknown option: $a" >&2; exit 2 ;;
  esac
done

say()  { printf '\n\033[1m== %s\033[0m\n' "$*"; }
fail() { printf '\033[31mERROR: %s\033[0m\n' "$*" >&2; exit 1; }

# --- database addresses ------------------------------------------------------
[ -r "$ENV_FILE" ]   || fail "$ENV_FILE not found"
[ -r "$OWNER_FILE" ] || fail "$OWNER_FILE not found (it holds OWNER_PW)"
API_DB_URL="$(grep '^DATABASE_URL=' "$ENV_FILE" | cut -d= -f2- | tr -d "\"'")"
[ -n "$API_DB_URL" ] || fail "DATABASE_URL missing in $ENV_FILE"
# shellcheck disable=SC1090
source "$OWNER_FILE"
[ -n "${OWNER_PW:-}" ] || fail "OWNER_PW missing in $OWNER_FILE"
OWNER_DB_URL="$(echo "$API_DB_URL" | sed "s#//orderbeat_api:[^@]*@#//orderbeat_owner:${OWNER_PW}@#")"
export PGCONNECT_TIMEOUT=10 PGOPTIONS="-c client_min_messages=warning"

q_owner() { psql "$OWNER_DB_URL" -X -At -v ON_ERROR_STOP=1 "$@"; }

say "Checking database logins"
who="$(q_owner -c 'select current_user' 2>&1)" || fail "cannot connect as owner: $who"
[ "$who" = orderbeat_owner ] || fail "owner address connects as '$who', expected orderbeat_owner"
rls="$(psql "$API_DB_URL" -X -At -c "select current_user || ' ' || row_security_active('users')" 2>&1)" \
  || fail "cannot connect as the API login: $rls"
[ "$rls" = "orderbeat_api true" ] || fail "API login check gave '$rls', expected 'orderbeat_api true' (row-level security)"
echo "owner: ok   api: ok (held to row-level security)"

# --- code ------------------------------------------------------------------------
if [ "$PULL" = 1 ] && [ "$MODE" = upgrade ]; then
  say "Pulling code"
  before="$(git rev-parse --short HEAD)"
  git pull --ff-only
  after="$(git rev-parse --short HEAD)"
  if [ "$before" = "$after" ]; then echo "already at $after"; else git log --oneline "$before..$after" | head -30; fi
fi
echo "code: $(git log -1 --format='%h %s')"

# --- migrations: which are pending ---------------------------------------------------
q_owner -q <<SQL
CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
SQL
if [ "$(q_owner -c 'select count(*) from schema_migrations')" = 0 ]; then
  echo "schema_migrations is new: recording 001-$BASELINE as already applied"
  for f in db/migrations/[0-9][0-9][0-9]_*.sql; do
    v="$(basename "$f" | cut -c1-3)"
    [ "$v" \> "$BASELINE" ] && continue
    q_owner -q -c "INSERT INTO schema_migrations (version) VALUES ('$v') ON CONFLICT DO NOTHING"
  done
fi
applied="$(q_owner -c 'select version from schema_migrations')"
pending=()
for f in db/migrations/[0-9][0-9][0-9]_*.sql; do
  v="$(basename "$f" | cut -c1-3)"
  grep -qx "$v" <<<"$applied" || pending+=("$f")
done
say "Migrations not yet applied: ${#pending[@]}"
for f in "${pending[@]}"; do echo "  $f"; done

if [ "$MODE" = status ]; then
  say "Running container"
  docker ps --filter "name=^${NAME}$" --format '{{.Names}}  {{.Image}}  {{.Status}}' || true
  exit 0
fi

# --- build -------------------------------------------------------------------------
say "Building image (the running API is untouched until this succeeds)"
docker build -t "$NAME:new" . || fail "build failed; nothing was changed (if the compiler was 'killed', check the swap file: free -h)"

# --- migrate -------------------------------------------------------------------------
for f in "${pending[@]}"; do
  v="$(basename "$f" | cut -c1-3)"
  say "Applying $f"
  q_owner -q -f "$f" || fail "$f failed; the old API is still running. Fix and run this script again."
  q_owner -q -c "INSERT INTO schema_migrations (version) VALUES ('$v') ON CONFLICT DO NOTHING"
done
others="$(q_owner -c "select count(*) from pg_tables where schemaname='public' and tableowner <> 'orderbeat_owner'")"
[ "$others" = 0 ] || echo "WARNING: $others table(s) not owned by orderbeat_owner; see DEPLOYMENT_RUNBOOK.md"

# --- swap the container ----------------------------------------------------------------
say "Starting the new API"
prev_image="$(docker inspect -f '{{.Image}}' "$NAME" 2>/dev/null || true)"
[ -n "$prev_image" ] && docker tag "$prev_image" "$NAME:previous"
run_container() {
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker run -d --name "$NAME" --restart unless-stopped \
    --env-file "$ENV_FILE" -p 127.0.0.1:8080:8080 "$1" >/dev/null
}
wait_ready() {
  for _ in $(seq 1 45); do
    if curl -fsS http://127.0.0.1:8080/readyz >/dev/null 2>&1; then return 0; fi
    if [ "$(docker inspect -f '{{.State.Running}}' "$NAME" 2>/dev/null)" != true ]; then return 1; fi
    sleep 2
  done
  return 1
}
run_container "$NAME:new"
if wait_ready; then
  docker tag "$NAME:new" "$NAME:latest"
  docker rmi "$NAME:new" >/dev/null 2>&1 || true
  docker image prune -f >/dev/null 2>&1 || true
  say "Done: API is ready"
  docker logs --tail 5 "$NAME" 2>&1
  echo
  echo "Web app: deploys from GitHub (Amplify) when main is pushed. Phone app: build and publish separately."
else
  echo "--- last log lines of the new container ---"
  docker logs --tail 40 "$NAME" 2>&1 || true
  if [ -n "$prev_image" ]; then
    say "New API did not become ready: starting the previous image again"
    run_container "$NAME:previous"
    wait_ready && echo "previous API is running again" || echo "previous API did not come up either: check docker logs $NAME"
  fi
  fail "upgrade failed (see the log lines above). Migrations that ran are kept; they only add things."
fi
