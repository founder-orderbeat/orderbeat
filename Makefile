PSQL ?= /opt/homebrew/opt/postgresql@16/bin/psql
DB_NAME ?= orderbeat_dev

.PHONY: migrate seed test-go test-web test-mobile test-all dev-api dev-agent dev-web dev-web-proxy dev-mobile dev-mock-tally build-agent-windows

# Applies the migrations $(DB_NAME) does not have yet, as your local superuser.
# A database with tables but no record of its migrations needs BASELINE=<last one it has>.
migrate:
	@PSQL="$(PSQL)" DB_NAME="$(DB_NAME)" BASELINE="$(BASELINE)" ./scripts/migrate.sh

seed:
	$(PSQL) -h 127.0.0.1 -d $(DB_NAME) -v ON_ERROR_STOP=1 -f db/seeds/001_dev_seed.sql

test-go:
	go vet ./... && go test -count=1 -v ./... && go build ./...

test-web:
	cd apps/web && npm run typecheck && npm run build

test-mobile:
	cd apps/mobile && npm run typecheck && npm test

test-all: test-go test-web test-mobile

dev-api:
	cd backend && APP_ENV=dev go run .

dev-agent:
	cd agent-lan && AGENT_DEV=1 TALLY_HTTP_URL="http://127.0.0.1:9000" CLOUD_API_URL="http://127.0.0.1:8080" go run .

# Release build: TDL_PUBLIC_KEY_B64 (the license/TDL signing public key) is baked in so
# the agent never trusts a key sent by the server.
build-agent-windows:
	@test -n "$(TDL_PUBLIC_KEY_B64)" || (echo "set TDL_PUBLIC_KEY_B64 to the TDL signing public key" && exit 1)
	mkdir -p dist && cd agent-lan && GOOS=windows GOARCH=amd64 go build -ldflags "-X main.embeddedTDLPublicKeyB64=$(TDL_PUBLIC_KEY_B64)" -o ../dist/agent-lan.exe .

dev-web:
	cd apps/web && npm run dev

# Dev only: serve the API through the web origin (localhost:3000/v1/*) so embedded browsers
# that block cross-port requests can log in. Does not affect production builds.
dev-web-proxy:
	cd apps/web && DEV_API_PROXY_TARGET=http://127.0.0.1:8080 NEXT_PUBLIC_API_URL=http://localhost:3000 npm run dev

dev-mobile:
	cd apps/mobile && npx expo start

dev-mock-tally:
	python3 -c 'from http.server import BaseHTTPRequestHandler, HTTPServer; H = type("H", (BaseHTTPRequestHandler,), {"do_POST": lambda self: (self.send_response(200), self.send_header("Content-Type","text/xml"), self.end_headers(), self.wfile.write(b"<ENVELOPE><HEADER><STATUS>1</STATUS></HEADER><BODY><DATA><IMPORTRESULT><CREATED>1</CREATED><LASTVCHID>49001</LASTVCHID><REMOTEID>TALLY-MOCK-49001</REMOTEID></IMPORTRESULT></DATA></BODY></ENVELOPE>"))}); HTTPServer(("127.0.0.1", 9000), H).serve_forever()'
