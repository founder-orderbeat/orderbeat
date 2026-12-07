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

# 3. Generate the key that encrypts stored provider API keys (32 random bytes, base64)
openssl rand -base64 32
```

Save the generated `JWT_SECRET`, `LICENSE_PUBLIC_KEY_B64`, `LICENSE_PRIVATE_KEY_B64` and `SECRETS_ENCRYPTION_KEY` in a password manager / AWS Secrets Manager. If `SECRETS_ENCRYPTION_KEY` is lost, provider keys saved in Super Admin → Integrations must be re-entered.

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

> **Important:** After running migrations, lock down the RDS Security Group so port `5432` is only reachable from your EC2/ECS Security Group (remove `0.0.0.0/0`).

---

## 4. Step 2 — Deploy Go Backend API

> **Note:** AWS App Runner stopped accepting new accounts in April 2026. Choose **Option A (EC2 `t4g.micro`)** to keep your **\$100 credit lasting 6+ months**, or **Option B (ECS Express Mode)** for zero server maintenance (~\$25/mo).

### Option A (Recommended for \$100 / 6-Month Budget): EC2 `t4g.micro` + Docker + Caddy (`$0–$6/mo`)

1. Open **AWS EC2 → Launch instance**:
   - **Name:** `orderbeat-api`
   - **OS:** Ubuntu Server 24.04 LTS (**64-bit Arm**)
   - **Instance type:** `t4g.micro`
   - **Key pair:** Create/select `.pem` key
   - **Network / Firewall:** Allow **SSH (22)** from My IP, **HTTP (80)** from Anywhere, **HTTPS (443)** from Anywhere.
2. Point DNS `A` record **`api.orderbeat.in`** → your EC2 **Public IPv4 address**.
3. SSH into EC2 and install Docker + Caddy:

```bash
sudo apt-get update && sudo apt-get install -y docker.io caddy git
sudo usermod -aG docker ubuntu
# Log out and back in, or run: newgrp docker
```

4. Clone the repo and build/run `orderbeat-api` using the root [Dockerfile](../Dockerfile):

```bash
git clone <your-repo-url> orderbeat && cd orderbeat
docker build -t orderbeat-api .

cat > ~/.orderbeat.env << 'EOF'
PORT=8080
# Production is the default; APP_ENV=dev is only for local development.
APP_ENV=production
DATABASE_URL=postgres://orderbeat_app:<PASSWORD>@<RDS_ENDPOINT>:5432/orderbeat-prod?sslmode=require
JWT_SECRET=<generated_64_char_hex>
LICENSE_PUBLIC_KEY_B64=<generated_ed25519_pub>
LICENSE_PRIVATE_KEY_B64=<generated_ed25519_priv>
SECRETS_ENCRYPTION_KEY=<generated_base64_32_bytes>
CORS_ALLOWED_ORIGINS=https://app.orderbeat.in,https://orderbeat.in,https://www.orderbeat.in
AI_PROVIDER=auto
# Caddy/ALB sits in front of the API and appends the client IP to X-Forwarded-For.
TRUST_PROXY_HEADERS=true
# Passkeys: the web app's domain, and every origin users sign in from.
WEBAUTHN_RP_ID=app.orderbeat.in
WEBAUTHN_ORIGINS=https://app.orderbeat.in
# Photos (delivery proof, shop-closed). Without a bucket they go to local disk and are lost on redeploy.
MEDIA_S3_BUCKET=<your-bucket-name>
MEDIA_S3_PREFIX=media
AWS_REGION=ap-south-1
EOF

docker run -d --name orderbeat-api --restart unless-stopped \
  --env-file ~/.orderbeat.env -p 127.0.0.1:8080:8080 orderbeat-api
```

#### Photo storage: S3 bucket and EC2 role (one-time)

Delivery-proof and shop-closed photos are stored in a private S3 bucket. Without `MEDIA_S3_BUCKET` the API still starts, but photos go to the container's disk and are lost on every redeploy.

**1. Create the bucket (S3 console)**
- Region: **Asia Pacific (Mumbai) `ap-south-1`**, same as the EC2 instance.
- Name: e.g. `orderbeat-media-prod` (any globally unique name).
- Keep **Block all public access** turned on. Users get 10-minute signed download links from the API; photos are never public.
- Encryption: leave the default (SSE-S3). The API also requests encryption on every upload.
- Leave the **bucket policy empty**. Access is granted through the EC2 role below. (A bucket policy needs a `Principal`; pasting the role policy there fails with "Missing required field Principal".)

**2. Create the EC2 role (IAM console)**
1. IAM → **Roles** → **Create role**.
2. Trusted entity: **AWS service**, use case **EC2** → **Next**.
3. Skip the permissions list → **Next** → role name `orderbeat-api-ec2` → **Create role**.
4. Open the role → **Add permissions** → **Create inline policy** → **JSON** tab, paste (replace the bucket name):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:PutObject", "s3:GetObject"],
      "Resource": "arn:aws:s3:::orderbeat-media-prod/media/*"
    }
  ]
}
```

5. **Next** → name it `orderbeat-media-access` → **Create policy**.

**3. Attach the role to the instance (EC2 console)**
- EC2 → **Instances** → select `orderbeat-api` → **Actions** → **Security** → **Modify IAM role** → choose `orderbeat-api-ec2` → **Update IAM role**.
- Check: the instance's **Security** tab now shows the role under **IAM role**. No restart is needed; the API picks up the role's credentials automatically. Do not put AWS access keys in the env file.

**4. Settings** (already in `~/.orderbeat.env` above): `MEDIA_S3_BUCKET=<bucket name>`, `MEDIA_S3_PREFIX=media`, `AWS_REGION=ap-south-1`.

Only Amazon S3 is supported. S3-compatible services (Cloudflare R2, DigitalOcean Spaces, MinIO) would need a custom endpoint setting in `backend/internal/media`.

#### Security group check

In the instance's **Security** tab, inbound rules should be:

| Port | Source | Why |
| --- | --- | --- |
| 22 (SSH) | **My IP** only | Admin access. Never `0.0.0.0/0` |
| 80 (HTTP) | Anywhere | Caddy redirects to HTTPS and renews certificates |
| 443 (HTTPS) | Anywhere | The API |

To fix an open SSH rule: click the security group (e.g. `launch-wizard-1`) → **Edit inbound rules** → port 22 rule → Source **My IP** → **Save rules**. Update it again if your office IP changes.

Run database migrations as the RDS master user (the schema owner), never as `orderbeat_app`. The API must connect as `orderbeat_app` so row-level security applies to it.

5. Configure Caddy for automatic free HTTPS (`api.orderbeat.in`):

```bash
echo "api.orderbeat.in {
  reverse_proxy 127.0.0.1:8080
}" | sudo tee /etc/caddy/Caddyfile
sudo systemctl restart caddy
```

6. Allow EC2's Security Group on RDS port `5432`, then verify `https://api.orderbeat.in/readyz` returns `{"status":"ready"}`.

#### Redeploying Backend Updates (EC2)
Whenever backend code changes are pushed to `main`, SSH into EC2 and run:

```bash
cd ~/orderbeat
git pull origin main
docker build -t orderbeat-api .
docker rm -f orderbeat-api
docker run -d --name orderbeat-api --restart unless-stopped \
  --env-file ~/.orderbeat.env -p 127.0.0.1:8080:8080 orderbeat-api
curl -s https://api.orderbeat.in/readyz
```

### Option B (Zero Server Maintenance, ~\$25/mo): Amazon ECS Express Mode

1. Create an **Amazon ECR** repository (`orderbeat-api`) and push the image built from [Dockerfile](../Dockerfile).
2. Open **Amazon ECS → Express Mode → Create service**:
   - **Image:** `<ECR_URI>:latest` · **Port:** `8080` · **Health Check:** `/readyz`
   - **Size:** `0.25 vCPU / 0.5 GB`
   - Add the same environment variables as above.
3. Attach custom domain `api.orderbeat.in` (note: ECS Express Mode provisions an Application Load Balancer at ~\$16–\$18/mo + Fargate compute).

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
