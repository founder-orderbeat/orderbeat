#!/usr/bin/env bash
# Build, vet and test everything against an isolated test database.
# Usage: ./scripts/verify.sh            (all)
#        ./scripts/verify.sh go         (backend + agent only)
#        ./scripts/verify.sh web|mobile (one frontend)
# Output is mirrored to .verify/verify.log so it can be shared.
set -uo pipefail
cd "$(dirname "$0")/.."
mkdir -p .verify
LOG=.verify/verify.log
exec > >(tee "$LOG") 2>&1

PSQL="${PSQL:-$(command -v psql || echo /opt/homebrew/opt/postgresql@16/bin/psql)}"
TEST_DB="${TEST_DB_NAME:-orderbeat_test}"
TARGET="${1:-all}"
export PGOPTIONS="-c client_min_messages=warning"
FAIL=0
step() { echo; echo "=== $* ==="; }
run() { "$@" || { echo "FAILED: $*"; FAIL=1; }; }

echo "verify started $(date) target=$TARGET branch=$(git branch --show-current) commit=$(git rev-parse --short HEAD)"

if [[ "$TARGET" == all || "$TARGET" == go ]]; then
  step "reset test database $TEST_DB"
  "$PSQL" -h 127.0.0.1 -d postgres -v ON_ERROR_STOP=1 -q -c "DROP DATABASE IF EXISTS $TEST_DB WITH (FORCE);" -c "CREATE DATABASE $TEST_DB;" || FAIL=1
  for f in db/migrations/*.sql db/seeds/*.sql; do
    "$PSQL" -h 127.0.0.1 -d "$TEST_DB" -v ON_ERROR_STOP=1 -q -f "$f" >/dev/null || { echo "FAILED migration $f"; FAIL=1; break; }
  done
  export DATABASE_URL="postgres://orderbeat_app:orderbeat_dev_pw@127.0.0.1:5432/$TEST_DB?sslmode=disable"
  step "go mod tidy";  run go mod tidy
  step "go vet";       run go vet ./...
  step "go build";     run go build ./...
  step "go test";      run go test -count=1 -v ./... > .verify/go-test.log 2>&1
  grep -E "^(--- (FAIL|SKIP)|FAIL|ok|panic)|^\s+\S+_test.go:[0-9]+:" .verify/go-test.log
  echo "go tests: $(grep -c '^--- PASS' .verify/go-test.log) passed, $(grep -c '^--- FAIL' .verify/go-test.log) failed, $(grep -c '^--- SKIP' .verify/go-test.log) skipped (full output: .verify/go-test.log)"
fi

if [[ "$TARGET" == all || "$TARGET" == web ]]; then
  step "web typecheck"; (cd apps/web && npx tsc --noEmit) || { echo "FAILED: web typecheck"; FAIL=1; }
fi

if [[ "$TARGET" == all || "$TARGET" == mobile ]]; then
  step "mobile typecheck + tests"; (cd apps/mobile && npx tsc --noEmit && npx vitest run) || { echo "FAILED: mobile"; FAIL=1; }
fi

echo
if [[ $FAIL -eq 0 ]]; then echo "VERIFY RESULT: PASS"; else echo "VERIFY RESULT: FAIL"; fi
exit $FAIL
