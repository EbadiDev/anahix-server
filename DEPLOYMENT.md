# Anahix Production Deployment Guide

## 1. Environment variables

The server refuses to start with `APP_ENV=production` unless insecure defaults are replaced.

```bash
APP_ENV=production
POSTGRES_HOST=127.0.0.1
POSTGRES_PORT=5432
POSTGRES_USER=anahix
POSTGRES_PASSWORD=<strong-random-password>
POSTGRES_DB=anahix_prod
POSTGRES_SSLMODE=require          # or disable for localhost-only Postgres

JWT_ACCESS_SECRET=<at-least-32-random-chars>
VAULT_MASTER_KEY=<at-least-32-random-chars>   # NEVER rotate without re-encrypting data

SITE_DOMAIN=https://anahix.ir
CORS_ALLOWED_ORIGINS=https://anahix.ir,https://www.anahix.ir

# Optional real social OAuth (leave empty to disable social login)
GOOGLE_CLIENT_ID=
GITHUB_CLIENT_ID=
GITHUB_CLIENT_SECRET=

ADMIN_BOOTSTRAP_EMAIL=admin@anahix.ir
ADMIN_BOOTSTRAP_PASSWORD=<strong-initial-admin-password>

# Optional flags
DISABLE_AUTO_MIGRATE=true        # recommended when running `migrate` as a deploy step
SEED_DEMO_DATA=false             # keep false in production
ALLOW_SOCIAL_SIMULATE=false      # keep false in production
```

## 2. Database migrations and one-time cleanup

```bash
cd server
go build -o bin/anahix-server main.go

# 1) Run schema migrations (tracked in schema_migrations)
./bin/anahix-server migrate --config etc/config.yaml

# 2) Dry-run legacy cleanup (old seeded accounts, payload-in-instructions, weak orders)
./bin/anahix-server scrub-legacy --config etc/config.yaml

# 3) Apply the cleanup once
./bin/anahix-server scrub-legacy --config etc/config.yaml --apply
```

`migrate` and server startup also encrypt legacy plaintext Payment.Config and secret SystemSetting values with the vault.

## 3. Required production configuration (in admin panel)

- **Payment gateways**: configure PayPing v3 token; it stays hidden from storefront until a token exists. Optional `endpoint` and `proxy` (http/https/socks5 URL) fields can be added to the gateway config JSON for Iran/abroad routing. The backend sets PayPing's return URL automatically to `https://<SITE_DOMAIN>/api/v1/payments/verify/payping?...` and redirects the browser to `/track`.
- **SMS.ir**: set API key + OTP template ID. In production a missing key causes OTP send to fail instead of simulating success.
- **5SIM / virtual numbers**: set `vn_api_key`; mock activation is removed.
- **InsightX / bot providers**: set provider API keys and test connection.
- **Delivery strategy**: link products/groups to providers before enabling.

## 4. Run behind reverse proxy (nginx)

```nginx
server {
    listen 443 ssl http2;
    server_name anahix.ir www.anahix.ir;
    # ssl_certificate ...; ssl_certificate_key ...;

    client_max_body_size 105m;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

The server uses `SetTrustedProxies(nil)` and binds to `0.0.0.0:8080` by default in `etc/config.yaml`; restrict firewall/security group to the reverse proxy if possible.

## 5. Systemd example

```ini
[Unit]
Description=Anahix Backend
After=network.target postgresql.service

[Service]
WorkingDirectory=/opt/anahix/server
EnvironmentFile=/etc/anahix/anahix.env
ExecStart=/opt/anahix/server/bin/anahix-server run --config /opt/anahix/server/etc/config.yaml
Restart=always
RestartSec=5
User=anahix
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
```

## 6. Deployment checklist

- [ ] `APP_ENV=production` and all secrets/DB env vars set.
- [ ] `migrate` executed successfully.
- [ ] `scrub-legacy --apply` executed once; legacy seeded admin accounts gone/disabled.
- [ ] Backup of PostgreSQL before first deploy and scheduled daily backups + restore test.
- [ ] `VAULT_MASTER_KEY` backed up securely; never change after inventory/secrets are encrypted without a re-encryption plan.
- [ ] PayPing real low-value payment verified end-to-end (callback, settlement, stock/coupon/referral update).
- [ ] SMS.ir OTP tested with real number.
- [ ] 5SIM / InsightX keys tested.
- [ ] `CORS_ALLOWED_ORIGINS` matches exact frontend origins.
- [ ] TLS certificate valid; HSTS configured at nginx.
- [ ] Initial admin email/password changed after first login (admin logs in through the unified login with email + password).
- [ ] Reverse proxy / firewall restricts direct :8080 exposure.
- [ ] Logs checked for absence of OTP/token leakage.
- [ ] Reaper running (expiry logs every 2 minutes when work occurs).
- [ ] CI green (`go vet ./...`, `go test ./...`, PostgreSQL integration job).

## 7. Social OAuth configuration (optional)

Backend:
- `GOOGLE_CLIENT_ID`: Google OAuth client ID used to verify Google ID tokens.
- `GITHUB_CLIENT_ID` / `GITHUB_CLIENT_SECRET`: GitHub OAuth App credentials; backend exchanges the authorization code for a verified profile.

Frontend build environment:
```bash
VITE_GOOGLE_CLIENT_ID=<same Google client id>
VITE_GITHUB_CLIENT_ID=<same GitHub client id>
```
When these are absent the social buttons are hidden. `VITE_SOCIAL_SIMULATE=true` is for local development only and must never be used in production.

## 8. Redis (optional, multi-instance)

Set `REDIS_ADDR` (and `REDIS_PASSWORD` / `REDIS_DB`) to enable Redis-backed distributed rate limiting. If Redis is unreachable the server logs a warning and falls back to the in-memory limiter.

PayPing v3 config example: `{"token":"...","endpoint":"https://api.payping.ir","proxy":""}` (proxy supports http/https/socks5; optional).

## 9. First-run initialization (/init)

For a fresh database with no active admin:

1. Start the server. If no active admin exists, it prints a one-time token:
   `🚀 [Init] No admin exists yet. First-run setup token: ...`
   (or set `INIT_TOKEN` yourself in the environment).
2. Open `https://<domain>/setup` (or call `POST /api/v1/init`) with:
   - init token
   - admin email + strong password
   - optional full name
3. The backend creates the admin customer and generates random
   `JWT_ACCESS_SECRET` + `VAULT_MASTER_KEY`, writing them to
   `INIT_SECRETS_FILE` / `ANAHIX_SECRETS_FILE` (default `etc/secrets.env`, 0600)
   and also returning them once in the response. Save them securely and restart.
4. `LoadConfig` automatically loads `etc/secrets.env` (or `ANAHIX_SECRETS_FILE`)
   for any environment variables that are not already set.
5. Once an active admin exists, `/api/v1/init` is permanently disabled.

## 10. Ticket uploads security
Ticket attachments (`/uploads/tickets/...`) are served only with short-lived HMAC-signed URLs (12h) generated by the API; direct unsigned access returns 403. Media uploads under `/uploads/media/...` remain public storefront assets.

## 11. Turnstile frontend
Backend Turnstile verification is enabled only when `TURNSTILE_SECRET` is set. For frontend, set `VITE_TURNSTILE_SITE_KEY` at build time; `AuthModal` renders the Turnstile widget and sends `turnstile_token` with OTP send / password login / register requests.

## 12. Background workers / multi-instance
Reaper, catalog sync, and supplier reconciliation are protected by a DB-backed `worker_leases` table so only one instance runs each worker at a time. Set `RUN_BACKGROUND_WORKERS=false` on instances where you want to disable them explicitly.

## 13. Backups
Use `server/scripts/backup-db.sh` (requires `pg_dump` and `PG*` env vars) for scheduled custom-format backups; keep at least 14 days and test restore.
