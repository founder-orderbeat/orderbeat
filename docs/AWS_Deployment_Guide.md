# OrderBeat — AWS Production Deployment Guide (`ap-south-1` Mumbai)

This guide covers deploying the complete **OrderBeat** platform to AWS using a **Cloud SaaS + Lightweight TallyPrime LAN Agent** architecture (no staging environment required initially; no iOS build required).

---

## 1. Production Architecture & Domains

| Component | App / Folder | Hosting | Recommended Domain |
| :--- | :--- | :--- | :--- |
| **Marketing Website** | `apps/website` | AWS Amplify | `orderbeat.in` / `www.orderbeat.in` |
| **Web Command Portal** | `apps/web` | AWS Amplify | `app.orderbeat.in` |
| **Backend API (Go)** | `backend/` | AWS App Runner (or ECS Fargate) | `api.orderbeat.in` |
| **Database** | `db/migrations/001`–`014` | Amazon RDS PostgreSQL 16 | Private VPC / SSL required |
| **Mobile App (Android)** | `apps/mobile` | Expo EAS Build (`.apk` / `.aab`) | Direct `.apk` or Google Play |
| **TallyPrime Connector** | `agent-lan/` | Customer Windows/Tally PC | Outbound HTTPS to `api.orderbeat.in` |

---

## 2. Generate Production Secrets (One-Time, Local Machine)

Run these locally before provisioning AWS services:

```bash
# 1. Generate 64-char JWT secret
openssl rand -hex 32

# 2. Generate Ed25519 License Keypair (for tenant_licenses)
cd /path/to/quicksilver
go run ./backend/cmd/licensegen -keygen
```

Save the generated `JWT_SECRET`, `LICENSE_PUBLIC_KEY_B64`, and `LICENSE_PRIVATE_KEY_B64` in a password manager / AWS Secrets Manager.

---

## 3. Step 1 — Provision Amazon RDS PostgreSQL 16

1. Open **AWS Console → RDS → Create database** in **Asia Pacific (Mumbai) `ap-south-1`**.
2. Choose:
   - **Engine:** PostgreSQL `16.x`
   - **Template:** Free tier / Dev-Test (`db.t4g.micro` or `db.t4g.small` with 20 GB gp3 storage)
   - **DB name:** `orderbeat-prod`
   - **Master username:** `orderbeat_app`
   - **Automated backups:** Enable (`7` days retention)
   - **Public access:** Temporarily `Yes` (restricted to your IP) while running initial migrations, or run migrations from an EC2/bastion inside the same VPC.
3. Run all migrations (`001` through `014`) against RDS:

```bash
export PROD_DB_URL="postgres://orderbeat_app:<PASSWORD>@<RDS_ENDPOINT>:5432/orderbeat-prod?sslmode=require"

for f in db/migrations/*.sql; do
  echo "Applying $f..."
  psql "$PROD_DB_URL" -v ON_ERROR_STOP=1 -f "$f"
done
```

> **Important:** After running migrations, lock down the RDS Security Group so port `5432` is only reachable from your App Runner VPC Connector / ECS Security Group (not `0.0.0.0/0`).

---

## 4. Step 2 — Deploy Go Backend API (AWS App Runner)

### A. Create `Dockerfile` at Repo Root

```dockerfile
FROM golang:1.24-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY backend/ ./backend/
RUN CGO_ENABLED=0 GOOS=linux go build -o /orderbeat-api ./backend

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /orderbeat-api /app/orderbeat-api
EXPOSE 8080
CMD ["/app/orderbeat-api"]
```

### B. Push Image to Amazon ECR & Create App Runner Service

1. Create an **ECR private repository** (`orderbeat-api`) in `ap-south-1` and push the Docker image.
2. Create an **AWS App Runner** service pointing to the ECR image:
   - **Port:** `8080`
   - **CPU / Memory:** `1 vCPU / 2 GB` (or `0.5 vCPU / 1 GB` for early pilot)
   - **Health Check:** HTTP `GET /readyz`
   - **VPC Connector:** Attach to the same VPC as RDS so App Runner reaches RDS over private networking.
3. Configure **Environment Variables** in App Runner:

```env
PORT=8080
APP_ENV=prod
DATABASE_URL=postgres://orderbeat_app:<PASSWORD>@<RDS_PRIVATE_HOST>:5432/orderbeat-prod?sslmode=require
JWT_SECRET=<generated_64_char_hex>
LICENSE_PUBLIC_KEY_B64=<generated_ed25519_pub>
LICENSE_PRIVATE_KEY_B64=<generated_ed25519_priv>
CORS_ALLOWED_ORIGINS=https://app.orderbeat.in,https://orderbeat.in,https://www.orderbeat.in
AI_PROVIDER=auto
GEMINI_API_KEY=<optional_or_configure_in_admin_ui>
```

4. Attach custom domain `api.orderbeat.in` in App Runner → **Custom domains** and add the CNAME verification records to your DNS provider. App Runner + ACM automatically provisions and renews the SSL certificate (`$0`).

---

## 5. Step 3 — Deploy Portal & Website (AWS Amplify)

### A. Web Command Portal (`apps/web` → `app.orderbeat.in`)
1. **AWS Amplify → Create new app → GitHub** → select repo `founder-orderbeat/orderbeat`, branch `main`.
2. Enable **Monorepo**, set **App root** to `apps/web`.
3. Build settings (`amplify.yml` auto-detected or custom):
   - Build command: `npm ci && npm run build`
   - Base directory: `apps/web`
4. Set **Environment Variables** in Amplify:
   - `NEXT_PUBLIC_API_URL=https://api.orderbeat.in`
   - *(Do **not** set `NEXT_PUBLIC_ENABLE_SANDBOX=true` on production; `/sandbox` will automatically require a logged-in `SUPER_ADMIN`, `PLATFORM_ADMIN`, `PLATFORM_SUPPORT`, or `PLATFORM_SALES` account.)*
5. **Domain management → Add domain** `app.orderbeat.in` (SSL via ACM is automatic and free).

### B. Marketing Website (`apps/website` → `orderbeat.in`)
1. Create a second **Amplify app** from the same repo/branch, setting **App root** to `apps/website`.
2. Set **Environment Variables**:
   - `NEXT_PUBLIC_API_URL=https://api.orderbeat.in`
   - `NEXT_PUBLIC_PORTAL_URL=https://app.orderbeat.in`
3. Attach custom domain `orderbeat.in` and `www.orderbeat.in`.

---

## 6. Step 4 — Post-Deployment Platform Configuration

1. Open `https://app.orderbeat.in` and verify `https://api.orderbeat.in/readyz` returns `{"status":"ready"}`.
2. Log in to Workspace `QS-PLATFORM` as `SUPER_ADMIN`:
   - Open **Admin → Integrations & Providers** to configure your live **SMS OTP Provider** (MSG91 / Twilio / Webhook), **WhatsApp Business API**, and **AI Provider keys**.
   - Open **Admin → Platform Team** to add/update real phone numbers for your 2nd `SUPER_ADMIN`, `PLATFORM_ADMIN`, `PLATFORM_SUPPORT`, and `PLATFORM_SALES` staff (and suspend/remove any unused dev seed phone numbers).
   - Open **Admin → Tenant Feature Flags** to control which modules are enabled per tenant (`tally_sync`, `ai_copilot`, `live_map_compliance`, `sales_targets`, `pjp_adherence`, `csv_reports`, `expenses_conveyance`, `custom_forms`, `team_chat`, etc.).

---

## 7. Step 5 — Build & Distribute Android App (`apps/mobile`)

1. Point the mobile app default server URL (or enter `https://api.orderbeat.in` on the login screen).
2. Build a directly installable Android `.apk`:

```bash
npm install -g eas-cli
eas login
cd apps/mobile
npm run build:android:apk
```

3. Share the generated `.apk` link with pilot field reps and delivery drivers (EAS manages the Android signing keystore automatically).
4. For Google Play Store later, run `npm run build:android:prod` to generate an `.aab`.

---

## 8. Step 6 — Observability, Logging & Backups

- **API Logs (CloudWatch):** The Go backend emits structured JSON logs (`request_id`, `method`, `path`, `status`, `duration_ms`, `user_id`, `company_id`, `role`, `support_request_id`) to `stdout`, automatically captured by **AWS CloudWatch Logs**. Set log retention to **30 days**.
- **CloudWatch Alarms (Set 3):**
  1. App Runner `5xx` responses > 5 in 5 minutes
  2. App Runner health check (`/readyz`) failure
  3. RDS FreeStorageSpace < 2 GB or CPU > 80%
- **Uptime & Frontend Errors:**
  - **UptimeRobot (Free):** Monitor `https://api.orderbeat.in/healthz`, `https://app.orderbeat.in`, and `https://orderbeat.in` every 5 minutes.
  - **Sentry (Free Tier):** Recommended for capturing client-side JS/React/Android crash stack traces.

---

## 9. Step 7 — Onboarding a Distributor (TallyPrime Connector)

1. Create the tenant in **Super Admin → Onboarding & Licenses** (`workspace_code`, GSTIN, initial license).
2. In the tenant's **Admin → 2. Tally Mapping & Conflict Rules**, generate an **Agent LAN Key** (`qsa_...`).
3. On the customer's Windows/TallyPrime PC, run `agent-lan` with `CLOUD_API_URL=https://api.orderbeat.in` and the generated `AGENT_LAN_TOKEN`. No inbound firewall ports or static IP are required.
