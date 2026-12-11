#!/usr/bin/env bash
# Applies the migrations a local database does not have yet, as your local
# superuser, and records each one in schema_migrations. Run it as `make migrate`.
# (The server uses scripts/upgrade-server.sh, which keeps the same record.)
#
#   DB_NAME=orderbeat_dev   the database
#   BASELINE=027            only for a database that has tables but no record yet:
#                           marks everything up to this number as already applied
set -euo pipefail
cd "$(dirname "$0")/.."
PSQL="${PSQL:-$(command -v psql || echo /opt/homebrew/opt/postgresql@16/bin/psql)}"
DB_NAME="${DB_NAME:-orderbeat_dev}"
BASELINE="${BASELINE:-}"
export PGOPTIONS="-c client_min_messages=warning"
q() { "$PSQL" -X -h "${PGHOST:-127.0.0.1}" -d "$DB_NAME" -v ON_ERROR_STOP=1 -q -At "$@"; }

state="$(q -c "SELECT (to_regclass('public.schema_migrations') IS NOT NULL) || ' ' || (to_regclass('public.companies') IS NOT NULL)")"
recorded=0
[ "${state%% *}" = true ] && recorded="$(q -c 'SELECT count(*) FROM schema_migrations')"

# Tables but no record: guessing could skip a migration or re-run one that is
# not safe to run twice (004 fails on any database with the later user roles).
if [ "$recorded" = 0 ] && [ "${state##* }" = true ]; then
  if ! ls db/migrations/"${BASELINE:-none}"_*.sql >/dev/null 2>&1; then
    echo "$DB_NAME has tables but no record of which migrations it has. Nothing was changed." >&2
    echo "Give the number of the last one it has, for example:  make migrate BASELINE=027" >&2
    exit 1
  fi
else
  BASELINE=""
fi

q -c "CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW())"
if [ -n "$BASELINE" ]; then
  sql=""
  for f in db/migrations/[0-9][0-9][0-9]_*.sql; do
    v="$(basename "$f" | cut -c1-3)"
    [ "$v" \> "$BASELINE" ] || sql="$sql INSERT INTO schema_migrations (version) VALUES ('$v') ON CONFLICT DO NOTHING;"
  done
  q -1 -c "$sql"
  echo "$DB_NAME: recorded 001-$BASELINE as already applied"
fi

applied="$(q -c 'SELECT version FROM schema_migrations')"
n=0
for f in db/migrations/[0-9][0-9][0-9]_*.sql; do
  v="$(basename "$f" | cut -c1-3)"
  grep -qx "$v" <<<"$applied" && continue
  # One transaction with its record, so a failure leaves nothing half done.
  # A file with its own BEGIN/COMMIT already runs in one.
  one="-1"
  grep -qiE '^[[:space:]]*BEGIN[[:space:]]*;' "$f" && one=""
  echo "applying $(basename "$f")"
  q $one -f "$f" -c "INSERT INTO schema_migrations (version) VALUES ('$v') ON CONFLICT DO NOTHING" >/dev/null \
    || { echo "$f failed. Fix it and run make migrate again; the ones before it are recorded." >&2; exit 1; }
  n=$((n + 1))
done
if [ "$n" = 0 ]; then echo "$DB_NAME: up to date"; else echo "$DB_NAME: $n applied"; fi
