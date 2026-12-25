package sqlite

import "github.com/GeWuYou/mergerail/internal/idguard"

// IdentifierPolicies is the machine-readable table-level authority verified by `just check-identifiers`.
// Every owned SQLite table MUST be classified here.
var IdentifierPolicies = map[string]idguard.TablePolicy{
	// Independent business entities (10): TEXT primary key with canonical UUIDv7 CHECK constraint.
	"users": {
		Kind: idguard.KindEntity,
		References: map[string]string{
			"role_id": "roles",
		},
		TextReferences: map[string]string{
			"external_id": "External Forge user identifier assigned by Gitea or Forgejo.",
		},
	},
	"roles": {
		Kind: idguard.KindEntity,
	},
	"api_tokens": {
		Kind: idguard.KindEntity,
	},
	"user_passkeys": {
		Kind: idguard.KindEntity,
		TextReferences: map[string]string{ //nolint:gosec // G101: policy documentation string, not a credential
			"credential_id": "WebAuthn/FIDO2 authenticator credential identifier (base64url).",
		},
	},
	"queue_items": {
		Kind: idguard.KindEntity,
	},
	"queue_batches": {
		Kind: idguard.KindEntity,
		TextReferences: map[string]string{
			"bisect_parent_id": "Optional parent queue_batches UUIDv7 identifier for bisect sub-candidates (empty for non-bisect batches).",
		},
	},
	"audit_events": {
		Kind: idguard.KindEntity,
	},
	"security_audit_logs": {
		Kind: idguard.KindEntity,
		TextReferences: map[string]string{
			"actor_id":   "Polymorphic historical actor identifier (user UUIDv7 or empty for system events).",
			"target_id":  "Polymorphic audit target identifier (entity UUIDv7, repository full name, session prefix, or natural key).",
			"request_id": "Diagnostic UUIDv7 request correlation identifier (empty for background or backfilled records).",
		},
	},
	"auth_sessions": {
		Kind: idguard.KindEntity,
		TextReferences: map[string]string{
			"family_id": "Logical UUIDv7 session family identifier grouping rotated refresh tokens.",
		},
	},
	"cli_auth_requests": {
		Kind: idguard.KindEntity,
		References: map[string]string{
			"oauth_client_id": "oauth_clients",
		},
	},
	"notification_channels": {
		Kind: idguard.KindEntity,
	},

	// Internal rolling telemetry (2): never exposed as public resource IDs.
	"webhook_deliveries": {
		Kind:   idguard.KindInternal,
		Reason: "High-churn 30-day rolling webhook delivery telemetry never exposed as a public resource ID.",
		TextReferences: map[string]string{
			"delivery_id": "External Forge webhook delivery correlation ID (X-Forgejo-Delivery, X-Gitea-Delivery, or X-GitHub-Delivery).",
		},
	},
	"notification_deliveries": {
		Kind:   idguard.KindInternal,
		Reason: "Rolling outbound notification delivery telemetry never exposed as a public resource ID.",
		TextReferences: map[string]string{
			"channel_id": "Historical notification channel UUIDv7 (or empty for legacy global webhook deliveries).",
		},
	},

	// Singleton configuration tables (2): fixed id = 1 with optimistic CAS version.
	"global_policy": {
		Kind:   idguard.KindSingleton,
		Reason: "Single-row instance global policy guarded by CHECK (id = 1) and CAS version.",
	},
	"system_settings": {
		Kind:   idguard.KindSingleton,
		Reason: "Single-row instance system settings guarded by CHECK (id = 1) and CAS version.",
	},

	// Natural key tables (5): domain-registered names, join tables, or migration filenames.
	"role_permissions": {
		Kind:   idguard.KindNatural,
		Reason: "Normalized role-to-capability join table keyed by composite (role_id, capability).",
	},
	"runner_pools": {
		Kind:   idguard.KindNatural,
		Reason: "User-configured runner pool keyed by its canonical pool name.",
	},
	"repo_overrides": {
		Kind:   idguard.KindNatural,
		Reason: "Per-repository runtime policy override keyed by Forge owner/repo full name.",
	},
	"known_repos": {
		Kind:   idguard.KindNatural,
		Reason: "Discovered Forge repository metadata cache keyed by owner/repo full name.",
	},
	"schema_migrations": {
		Kind:   idguard.KindNatural,
		Reason: "Forward-only SQLite migration ledger keyed by numbered migration filename.",
	},

	// Security lookup tables (2): key or OAuth 2.1 public client lookup semantics.
	"system_secrets": {
		Kind:   idguard.KindSecurity,
		Reason: "Internal server signing/encryption secret store keyed by secret purpose name.",
	},
	"oauth_clients": {
		Kind:   idguard.KindSecurity,
		Reason: "Dynamically registered RFC 7591 OAuth 2.1 public MCP client keyed by opaque client_id.",
	},
}
