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
| **Revocable Service API Tokens (`mrk_...`)** | Minted via `/access` or `POST /api/v1/auth/tokens` | Recommended for Prometheus scrapes, CI hooks, and headless automation scripts. Supports optional expiry and narrow capability scopes (e.g. `role: viewer`, `scopes: ["metrics.read"]`). Plaintext is displayed once; only SHA-256 hash and prefix are stored. |
| **CLI & MCP Browser Authorization (Loopback PKCE / Device)** | `mergerail auth login --url <url> [--device] [--preset analyst\|operator\|tuner]` | Recommended for interactive CLI and AI-agent stdio MCP sessions (`mergerail mcp`). Issues scope-capped rotating dual-token sessions (`session_kind = "cli"`) authorized by a signed-in human in the browser without copying static tokens. |
| **Remote Streamable HTTP MCP (`/mcp`) + OAuth 2.1** | `https://<your-mq-domain>/mcp` (automatic OAuth 2.1 discovery or `Authorization: Bearer mrk_...`) | Recommended for remote MCP hosts (Cursor, Claude Desktop/Code, VS Code, Windsurf, Antigravity) without installing a local CLI binary. Supports RFC 9728/8414 discovery, RFC 7591 public PKCE registration, browser consent, and RFC 8707 audience-bound JWTs (`session_kind = "mcp"`). |

### CLI & MCP Browser Authorization Flow

1. **Loopback + PKCE S256 (default)** and **Device Polling (`--device`)**:
   - The CLI generates a high-entropy PKCE `code_verifier` + S256 `code_challenge` and calls `POST /api/v1/auth/cli/start` (binding an ephemeral `http://127.0.0.1:<port>/callback` listener in loopback mode).
   - Server-side `ValidateLoopbackURI` strictly allows only `http://127.0.0.1:<1024..65535>/callback` or `http://[::1]:<1024..65535>/callback` with empty userinfo, query, and fragment.
   - The human signs in via the browser (including safe relative `?return_to=` preservation through Forge OAuth2) and reviews the `client_name`, `user_code` (`XXXX-XXXX`), `requested_ip`, role cap, capability scopes, and session TTL (`1..365` days, default `30` days) before approving (`POST /api/v1/auth/cli/requests/{id}/approve`) or denying (`POST /api/v1/auth/cli/requests/{id}/deny`).
   - Approving users can never grant a role or capability above their own effective permissions.
   - Loopback approvals return a one-time `code` (60s TTL) + `state` to `127.0.0.1:<port>/callback`, which the CLI exchanges via `POST /api/v1/auth/cli/exchange` with its `code_verifier`. Device mode polls `POST /api/v1/auth/cli/poll` with `device_code` + `code_verifier`.
2. **Scope-Capped Rotating Dual-Token Sessions & Cross-Process File Locking**:
   - CLI sessions persist `session_kind = "cli"`, `client_name`, `role_cap`, and `scopes_json` on `auth_sessions` and preserve those caps across every atomic rotation (`POST /api/v1/auth/cli/refresh`).
   - Effective permissions are evaluated on every API call as `min(session.role_cap, user.role) ∩ session.scopes`.
   - **Strict Web-vs-CLI Isolation**: `/api/v1/auth/cli/refresh` rejects web cookie refresh tokens and `/api/v1/auth/refresh` rejects CLI refresh tokens without consuming them.
   - **Immediate Revocation**: Every Access JWT carrying a `sid` claim is checked against active session family state in SQLite, so revoking a session family in `/access` or via `mergerail auth logout` invalidates active Access JWTs immediately.
   - `railclient` serializes proactive (`< 60s` remaining) and reactive (`401`) refreshes using a cross-process lock file (`<config-dir>/config.lock`) + atomic `0600` temp-file rename (`config.json`), reloading disk state under the lock so concurrent `mergerail` CLI and `mergerail mcp` processes reuse freshly rotated tokens instead of triggering replay revocation.

### Remote Streamable HTTP `/mcp` & OAuth 2.1 Discovery

Remote MCP clients connect directly to `POST /mcp` without a local CLI binary:

1. **OAuth 2.1 Discovery & Dynamic Client Registration (Public PKCE Only)**:
   - Unauthenticated requests to `/mcp` (`POST`, `GET`, `DELETE`) return `401 Unauthorized` with `WWW-Authenticate: Bearer resource_metadata="<publicBase>/.well-known/oauth-protected-resource/mcp"` and `Cache-Control: no-store`.
   - Metadata endpoints: `GET /.well-known/oauth-protected-resource` (and `/mcp`), `GET /.well-known/oauth-authorization-server`.
   - `POST /oauth/register` (RFC 7591, rate-limited `15/min`) registers public PKCE clients (`token_endpoint_auth_method: "none"`, `client_id` prefix `mr_mcp_`) with 1–8 validated `redirect_uris` (RFC 8252 loopback HTTP `127.0.0.1`/`localhost`/`[::1]`, `https://`, or allowlisted IDE schemes `cursor`, `vscode`, `vscode-insiders`, `windsurf`, `antigravity`, `claude`; rejects `javascript:`, `data:`, `file:`, fragments, userinfo, and non-loopback `http://`).
   - `GET /oauth/authorize` verifies `client_id` and exact `redirect_uri` match before ever redirecting (unverified pairs render a direct `400` error page), validates `response_type=code`, `code_challenge_method=S256`, and RFC 8707 `resource`, then redirects the user to `/cli/authorize/{id}` for human role/scope consent.
   - `POST /oauth/token` (rate-limited `45/min`) supports `authorization_code` (one-time code + PKCE S256 + `client_id`/`redirect_uri`/`resource` binding) and `refresh_token` (atomic rotation with replay family revocation, strictly isolated to `session_kind = "mcp"`).
2. **RFC 8707 Audience & Session Isolation**:
   - MCP OAuth 2.1 Access JWTs carry `aud = "<publicBase>/mcp"` and `session_kind = "mcp"`.
   - `/api/v1/*` rejects any JWT with a non-empty `aud` claim or `session_kind = "mcp"`.
   - `/mcp` requires either an active `session_kind = "mcp"` JWT matching the canonical `/mcp` resource URI, a revocable `mrk_...` Service API Token, or `MERGERAIL_ADMIN_TOKEN` — enforcing the exact same R1 capability RBAC via the in-process handler backend.
3. **Streamable HTTP Transport Hardening**:
   - Non-empty `Origin` headers are validated against `CheckTrustedOrigin` (`403 Forbidden` on untrusted origins; `OPTIONS /mcp` emits CORS headers only for trusted origins).
   - `MCP-Protocol-Version` headers are validated against supported revisions (`2025-06-18`, `2025-03-26`, `2024-11-05`; unsupported versions return `400`).
   - `Mcp-Session-Id` is allocated on `initialize`, bounded (idle TTL 2h, max 1024 entries), bound to `(user_id, session_family_id)`, validated on subsequent requests (`404` on unknown/mismatched owner), and explicitly removable via `DELETE /mcp` (`204 No Content`).
   - `POST /mcp` enforces a 2 MiB body cap, returns `202 Accepted` for JSON-RPC notifications, and responds with `application/json` (or `text/event-stream` when `Accept` requests SSE exclusively); `GET /mcp` returns `405 Method Not Allowed` after auth.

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
| `users.manage` | — | — | ✅ | `/users`, role/disable updates, all-user session & token management, `/system/settings/*` |

### Dynamic System Settings (`/api/v1/system/settings`)
- **Single-Row CAS Persistence**: Persisted in SQLite `system_settings` (`id = 1`, migration `009_system_settings.sql`) with optimistic CAS version checks (`409 Conflict` on concurrent edits) and bootstrapped from startup environment defaults.
- **Live Security & Session Controls**: `access_token_ttl_min` (`5..120`), `refresh_token_ttl_days` (`1..365`), `cli_refresh_token_ttl_days` (`1..365`), `default_oauth_role` (`viewer`|`operator`|`admin`), and `webauthn_enabled` take effect immediately on `auth.Service` without restarting `mergeraild`.
- **Write-Only Webhook Signing Secret**: `notify_webhook_secret` is accepted only on `PUT /api/v1/system/settings`, preserved when omitted/blank unless `clear_notify_webhook_secret: true` is passed, never echoed in `GET` or `PUT` responses (`notify_webhook_secret_configured: bool`), and redacted from `system_settings_updated` audit events. Outbound notifications sign raw JSON bodies with HMAC-SHA256 in `X-MergeRail-Signature-256: sha256=<hex>`.
- **Safe Hot SQLite Backups**: `POST /api/v1/system/settings/backup` generates a server-controlled timestamped filename (`mergerail-backup-*.db`) inside `<sqlite-dir>/backups/` via `VACUUM INTO`, never accepting caller-supplied filesystem paths, automatically prunes older manual backups beyond the 10 most recent snapshots (isolated from `mergerail-pre-*.db` pre-update snapshots), and records `system_backup_created`.

### Invariants
- **Last-Admin Protection**: Demoting or disabling the last active `admin` user returns `409 Conflict` (`last_admin`).
- **No Privilege Escalation on API Tokens**: A user can never mint an API token with a higher role than their own, and runtime token permissions are computed as `min(token.role, owner.role) ∩ token.scopes`.
- **Audit Trail Attribution**: All mutating operations and auth events persist `audit_events.actor`.
- **Authenticated, Capability-Filtered SSE (`GET /api/v1/stream`)**: Protected by `adminAuthMiddleware` using `Authorization: Bearer <token>` only (query-string tokens such as `?token=` are never accepted). On connect, `HandleStream` computes the actor's authorized topic set via `auth.Authorize` (`overview`/`analytics` ← `dashboard.read`, `queues` ← `queues.read`, `events` ← `events.read`, `repos` ← `repos.read`, `policies` ← `policies.read`, `settings` ← `users.manage`), returning `403 Forbidden` if the caller holds no streamable read capability and filtering every emitted `invalidate` frame to that caller's authorized topics only.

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

    # Disable buffering and extend read timeout for authenticated SSE stream
    location = /api/v1/stream {
        proxy_pass http://127.0.0.1:8090;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_cache off;
        chunked_transfer_encoding on;
        proxy_read_timeout 3600s;
    }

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
