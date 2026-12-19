# Security, Dual-Token Authentication & Capability RBAC

This document specifies the authentication, session lifecycle, authorization model, and reverse-proxy hardening contract for `mergerail` (`v0.5.0+`).

---

## 1. Standard Dual-Token Session Lifecycle

Whenever `MERGERAIL_ADMIN_TOKEN` or Gitea OAuth2 (`MERGERAIL_FORGE_OAUTH_CLIENT_ID` + `MERGERAIL_FORGE_OAUTH_CLIENT_SECRET`) is configured, `mergerail` enforces standard **Dual-Token Authentication**:

1. **Short-Lived Access JWT (`Authorization: Bearer <jwt>`)**
   - Signed with HS256 using `MERGERAIL_JWT_SECRET` (or an automatically generated 256-bit random secret persisted in SQLite `system_secrets` under `jwt_hs256_secret`).
   - Default TTL: **15 minutes** (`MERGERAIL_ACCESS_TOKEN_TTL_MIN=15`), strict algorithm pinning (`alg == "HS256"` only; rejects `alg=none`), `iss == "mergerail"`, `30s` clock skew tolerance.
   - Stored **strictly in JavaScript memory** (`frontend/src/api/client.ts`) — never persisted in `localStorage` or `sessionStorage`.
   - On every authenticated request, the backend reloads the user's authoritative `role` and `disabled` flag from SQLite so role downgrades or account disabling take effect immediately.
2. **Rotating Opaque Refresh Token (`mergerail_refresh` Cookie)**
   - 256-bit cryptographically random opaque token; only its **SHA-256 hash** is persisted in SQLite `auth_sessions` (never plaintext, and never `MERGERAIL_ADMIN_TOKEN`).
   - Cookie flags: `HttpOnly; SameSite=Lax; Path=/api/v1/auth` with `Secure` enabled automatically when served over TLS or `X-Forwarded-Proto: https`.
   - Default TTL: **7 days** (`MERGERAIL_REFRESH_TOKEN_TTL_DAYS=7`).
   - **Atomic Rotation & Reuse Detection**: Every `POST /api/v1/auth/refresh` atomically marks the previous token `consumed_at` and issues a fresh successor in the same `family_id`. Replaying any already-consumed or revoked token returns `401 token_reused`, **revokes the entire `family_id`** (locking out both attacker and victim), and writes an `auth_token_reuse_detected` audit event.
   - The frontend uses a **single-flight refresh lock** (`refreshSessionOnce()`) so concurrent `401` responses coalesce into a single refresh request and never trigger false-positive replay revocations.
3. **CSRF & Brute-Force Defenses**
   - Cookie-sensitive endpoints (`POST /api/v1/auth/login`, `/refresh`, `/logout`) enforce `Sec-Fetch-Site != "cross-site"` and validate the `Origin` header against `MERGERAIL_PUBLIC_URL`, `MERGERAIL_TRUSTED_ORIGINS`, or the request's own `Host`.
   - Per-IP sliding-window rate limiting guards `/api/v1/auth/login` (`15 req/min`) and `/api/v1/auth/refresh` (`45 req/min`), returning `429 Too Many Requests` with `Retry-After`.
   - Expired and revoked `auth_sessions` rows are pruned automatically on the background idle reconcile tick.

---

## 2. Login Sources

| Source | Configuration | Intended Use |
| :--- | :--- | :--- |
| **Gitea OAuth2 (Authorization Code + PKCE S256)** | `MERGERAIL_PUBLIC_URL`, `MERGERAIL_FORGE_PUBLIC_URL`, `MERGERAIL_FORGE_OAUTH_CLIENT_ID`, `MERGERAIL_FORGE_OAUTH_CLIENT_SECRET` | Primary human login. First-time Gitea site admins (`is_admin: true`) are provisioned as `admin`; other Gitea users start as `viewer` and can be promoted under **Access Control** (`/access`). |
| **Break-Glass `MERGERAIL_ADMIN_TOKEN`** | `MERGERAIL_ADMIN_TOKEN` | Emergency administrator sign-in (issues a normal dual-token session under the `admin-token` break-glass account) and backward-compatible static `Authorization: Bearer <MERGERAIL_ADMIN_TOKEN>` header for legacy automation. |
| **Revocable Service API Tokens (`mrk_...`)** | Minted via `/access` or `POST /api/v1/auth/tokens` | Recommended for Prometheus scrapes, CI hooks, and CLI scripts. Supports optional expiry and narrow capability scopes (e.g. `role: viewer`, `scopes: ["metrics.read"]`). Plaintext is displayed once; only SHA-256 hash and prefix are stored. |

### Gitea OAuth2 Setup

1. In Gitea (**Settings → Applications → Manage OAuth2 Applications** or via `POST /api/v1/user/applications/oauth2`), create a confidential OAuth2 application:
   - **Application Name**: `MergeRail`
   - **Redirect URI**: `https://<your-mq-domain>/api/v1/auth/oauth/forge/callback`
2. Set environment variables on `mergerail`:
   ```dotenv
   MERGERAIL_PUBLIC_URL=https://mq.example.com
   MERGERAIL_FORGE_URL=http://gitea:3000                 # Internal Docker sidecar URL for server-to-server token exchange
   MERGERAIL_FORGE_PUBLIC_URL=https://gitea.example.com  # Public browser URL for /login/oauth/authorize redirect
   MERGERAIL_TRUSTED_ORIGINS=https://mq.example.com
   MERGERAIL_FORGE_OAUTH_CLIENT_ID=<client-id>
   MERGERAIL_FORGE_OAUTH_CLIENT_SECRET=<client-secret>
   ```

---

## 3. R1 Capability-Backed RBAC Model

Every `/api/v1/*` handler and `/metrics` calls `auth.Authorize(actor, capability)` (fail-closed). Built-in roles map to 11 strongly-typed capabilities:

| Capability | `viewer` | `operator` | `admin` | Protected Surfaces |
| :--- | :---: | :---: | :---: | :--- |
| `dashboard.read` | ✅ | ✅ | ✅ | `/overview`, `/analytics`, own `/auth/sessions`, own `/auth/tokens` |
| `queues.read` | ✅ | ✅ | ✅ | `/queues`, `/queues/history` |
| `queues.operate` | — | ✅ | ✅ | `reconcile`, `pause`, `resume`, `promote`, `eject`, `retry`, `batch/abort` |
| `repos.read` | ✅ | ✅ | ✅ | `/repos` diagnostics |
| `repos.write` | — | ✅ | ✅ | `sync-labels`, `enable-batch-prerequisites` |
| `policies.read` | ✅ | ✅ | ✅ | Read global policy, pools, repo overrides |
| `policies.write` | — | — | ✅ | Mutate global policy, pools, repo overrides |
| `events.read` | ✅ | ✅ | ✅ | `/events` audit trail (includes `actor` column) |
| `metrics.read` | ✅ | ✅ | ✅ | `GET /metrics` (Prometheus / OpenMetrics) |
| `system.update` | — | — | ✅ | Check/apply self-update (`/system/update/*`) |
| `users.manage` | — | — | ✅ | `/users`, role/disable updates, all-user session & token management |

### Invariants
- **Last-Admin Protection**: Demoting or disabling the last active `admin` user returns `409 Conflict` (`last_admin`).
- **No Privilege Escalation on API Tokens**: A user can never mint an API token with a higher role than their own, and runtime token permissions are computed as `min(token.role, owner.role) ∩ token.scopes`.
- **Audit Trail Attribution**: All mutating operations and auth events persist `audit_events.actor`.

---

## 4. Hardened Nginx Reverse Proxy Template

When publishing the console on a dedicated HTTPS subdomain (e.g., `https://mq.example.com`) while Gitea delivers webhooks over the internal Docker network (`http://mergerail:8090/webhook`):

```nginx
server {
    listen 80;
    listen [::]:80;
    server_name mq.example.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    listen [::]:443 ssl;
    http2 on;
    server_name mq.example.com;

    ssl_certificate     /path/to/fullchain.pem;
    ssl_certificate_key /path/to/privkey.pem;
    ssl_protocols       TLSv1.2 TLSv1.3;

    # Security & non-indexing headers
    add_header X-Robots-Tag "noindex, nofollow" always;
    add_header X-Frame-Options "DENY" always;
    add_header X-Content-Type-Options "nosniff" always;
    add_header Referrer-Policy "strict-origin-when-cross-origin" always;

    # Block public access to internal webhook and Prometheus metrics endpoints
    location = /webhook { return 404; }
    location = /metrics { return 404; }

    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 60s;
    }
}
```
