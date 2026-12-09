// Package e2e holds OrderBeat's end-to-end tests. They run against a live API
// (and a fake Tally) and are built only with the e2e tag:
//
//	./scripts/e2e.sh                 # starts a throwaway database and API, runs everything
//	E2E_API_URL=http://127.0.0.1:8080 go test -tags e2e -count=1 ./e2e/   # against an API you started
//
// Each run creates its own companies (workspace codes E2E<run><letter>), so it
// never depends on, or changes, other data in the database.
package e2e
