PSQL ?= /opt/homebrew/opt/postgresql@16/bin/psql
DB_NAME ?= orderbeat_dev

.PHONY: migrate seed test-go test-web test-mobile test-all dev-api dev-agent dev-web dev-mobile dev-mock-tally build-agent-windows

migrate:
	$(PSQL) -h 127.0.0.1 -d $(DB_NAME) -v ON_ERROR_STOP=1 \
		-f db/migrations/001_sprint1_core_and_ai_ready.sql \
		-f db/migrations/002_edd_v13_27_full_schema.sql \
		-f db/migrations/003_prod_hardening.sql \
		-f db/migrations/004_super_admin_platform.sql \
		-f db/migrations/005_sync_halt_and_gst_print.sql \
		-f db/migrations/006_platform_billing_flags_ota.sql \
		-f db/migrations/007_production_schema_normalization.sql \
		-f db/migrations/008_platform_support_role.sql \
		-f db/migrations/009_demo_requests.sql \
		-f db/migrations/010_platform_sales_and_lead_timeline.sql \
		-f db/migrations/011_platform_admin_and_license_requests.sql \
		-f db/migrations/012_targets_pjp_compliance.sql \
		-f db/migrations/013_expenses_forms_chat.sql \
		-f db/migrations/014_new_feature_flags.sql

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
	cd backend && go run .

dev-agent:
	cd agent-lan && TALLY_HTTP_URL="http://127.0.0.1:9000" CLOUD_API_URL="http://127.0.0.1:8080" go run .

build-agent-windows:
	mkdir -p dist && cd agent-lan && GOOS=windows GOARCH=amd64 go build -o ../dist/agent-lan.exe .

dev-web:
	cd apps/web && npm run dev

dev-mobile:
	cd apps/mobile && npx expo start

dev-mock-tally:
	python3 -c 'from http.server import BaseHTTPRequestHandler, HTTPServer; H = type("H", (BaseHTTPRequestHandler,), {"do_POST": lambda self: (self.send_response(200), self.send_header("Content-Type","text/xml"), self.end_headers(), self.wfile.write(b"<ENVELOPE><HEADER><STATUS>1</STATUS></HEADER><BODY><DATA><IMPORTRESULT><CREATED>1</CREATED><LASTVCHID>49001</LASTVCHID><REMOTEID>TALLY-MOCK-49001</REMOTEID></IMPORTRESULT></DATA></BODY></ENVELOPE>"))}); HTTPServer(("127.0.0.1", 9000), H).serve_forever()'
