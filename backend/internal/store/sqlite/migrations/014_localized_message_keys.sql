-- Additive structured localization keys and interpolation params for Web UI rendering.
-- Existing English text columns are preserved intact for CLI and MCP agent consumers.

ALTER TABLE audit_events ADD COLUMN message_key TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_events ADD COLUMN message_params_json TEXT NOT NULL DEFAULT '';

ALTER TABLE security_audit_logs ADD COLUMN summary_key TEXT NOT NULL DEFAULT '';
ALTER TABLE security_audit_logs ADD COLUMN summary_params_json TEXT NOT NULL DEFAULT '';

ALTER TABLE queue_items ADD COLUMN last_error_key TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_items ADD COLUMN last_error_params_json TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_items ADD COLUMN last_ci_summary_key TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_items ADD COLUMN last_ci_summary_params_json TEXT NOT NULL DEFAULT '';

ALTER TABLE queue_batches ADD COLUMN last_error_key TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_batches ADD COLUMN last_error_params_json TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_batches ADD COLUMN last_ci_summary_key TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_batches ADD COLUMN last_ci_summary_params_json TEXT NOT NULL DEFAULT '';
