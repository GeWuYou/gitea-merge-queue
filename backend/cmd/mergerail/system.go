package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func runSettings(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"get"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "get":
		return runSettingsGet(ctx, cli, opts, args[1:], stdout, stderr)
	case "set":
		return runSettingsSet(ctx, cli, opts, args[1:], stdout, stderr)
	case "probe-forge":
		return runSettingsProbeForge(ctx, cli, opts, args[1:], stdout, stderr)
	case "backup":
		return runSettingsBackup(ctx, cli, opts, args[1:], stdout, stderr)
	case "backups":
		return runSettingsBackups(ctx, cli, opts, args[1:], stdout, stderr)
	case "notify-test":
		return runSettingsNotifyTest(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown settings subcommand %q (expected: get|set|probe-forge|backup|backups|notify-test)", args[0])
	}
}

func runSettingsGet(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("settings get", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.GetSystemSettings(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	s := res.Settings
	outf(stdout, "System Settings v%d (auth_mode=%s, forge=%s:%s):\n", res.Version, res.AuthMode, res.ForgeType, res.ForgeURL)
	outf(stdout, "  tokens: access_ttl=%dm refresh_ttl=%dd cli_refresh_ttl=%dd default_oauth_role=%s webauthn=%v\n",
		s.AccessTokenTTLMin, s.RefreshTokenTTLDays, s.CliRefreshTokenTTLDays, s.DefaultOauthRole, s.WebauthnEnabled)
	outf(stdout, "  ops: log_level=%s webhook_retention=%dd audit_retention=%dd security_audit_retention=%dd\n",
		s.LogLevel, s.WebhookRetentionDays, s.AuditRetentionDays, s.SecurityAuditRetentionDays)
	outf(stdout, "  updates: check_enabled=%v channel=%s cleanup_old_artifacts=%v\n",
		s.UpdateCheckEnabled, s.UpdateChannel, s.UpdateCleanupOldArtifacts)
	outf(stdout, "  notify: webhook_url=%q secret_configured=%v events=%v\n",
		s.NotifyWebhookURL, res.NotifyWebhookSecretConfigured, s.NotifyEvents)
	return nil
}

func runSettingsProbeForge(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("settings probe-forge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.ProbeForgeConnection(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Forge probe (%s): ok=%v latency=%dms bot=%s message=%s\n",
		res.ForgeType, res.Ok, res.LatencyMs, strVal(res.BotLogin), strVal(res.Message))
	return nil
}

func runSettingsBackup(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("settings backup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.CreateSystemBackup(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Created backup %s (%d bytes at %s)\n", res.Filename, res.SizeBytes, res.CreatedAt.Format("2006-01-02 15:04:05"))
	return nil
}

func runSettingsNotifyTest(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("settings notify-test", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.SendTestNotification(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Notify test: ok=%v status=%d latency=%dms error=%s\n",
		res.Ok, res.StatusCode, res.LatencyMs, strVal(res.Error))
	return nil
}

func runSettingsSet(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	patch, asJSON, err := parseSettingsSetFlags(opts, args, stderr)
	if err != nil {
		return err
	}
	saved, err := cli.PatchSystemSettings(ctx, patch)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSON(stdout, saved)
	}
	outf(stdout, "Saved system settings v%d (log_level=%s, webauthn=%v, update_channel=%s)\n",
		saved.Version, saved.Settings.LogLevel, saved.Settings.WebauthnEnabled, saved.Settings.UpdateChannel)
	return nil
}

func parseSettingsSetFlags(opts globalOpts, args []string, stderr io.Writer) (railclient.SystemSettingsPatch, bool, error) {
	fs := flag.NewFlagSet("settings set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	accessTTL := fs.Int("access-token-ttl-min", 0, "Access token TTL in minutes")
	refreshTTL := fs.Int("refresh-token-ttl-days", 0, "Browser refresh token TTL in days")
	cliRefreshTTL := fs.Int("cli-refresh-token-ttl-days", 0, "CLI/MCP refresh token TTL in days")
	defaultRole := fs.String("default-oauth-role", "", "Default OAuth role: viewer|operator|admin")
	webauthn := fs.String("webauthn-enabled", "", "true|false")
	logLevel := fs.String("log-level", "", "debug|info|warn|error")
	webhookRet := fs.Int("webhook-retention-days", 0, "Webhook delivery retention days")
	auditRet := fs.Int("audit-retention-days", 0, "Queue event retention days")
	secAuditRet := fs.Int("security-audit-retention-days", 0, "Security audit log retention days (>= 7)")
	updateCheck := fs.String("update-check-enabled", "", "true|false")
	updateCleanup := fs.String("update-cleanup-old-artifacts", "", "true|false")
	updateChannel := fs.String("update-channel", "", "stable|prerelease")
	notifyURL := fs.String("notify-webhook-url", "", "Notification webhook URL (pass \"\" to clear)")
	notifySecret := fs.String("notify-webhook-secret", "", "Write-only notification webhook HMAC secret")
	clearSecret := fs.Bool("clear-notify-webhook-secret", false, "Clear saved notification webhook secret")
	notifyEvents := fs.String("notify-events", "", "Comma-separated event types (pr_ejected,batch_fallback,webhook_signature_error,update_available,runner_offline)")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return railclient.SystemSettingsPatch{}, false, err
	}

	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	var patch railclient.SystemSettingsPatch
	if err := parseOptionalBools([]boolFlagSpec{
		{"--webauthn-enabled", *webauthn, &patch.WebAuthnEnabled},
		{"--update-check-enabled", *updateCheck, &patch.UpdateCheckEnabled},
		{"--update-cleanup-old-artifacts", *updateCleanup, &patch.UpdateCleanupOldArtifacts},
	}); err != nil {
		return railclient.SystemSettingsPatch{}, false, err
	}
	applyVisitedInt(visited, "access-token-ttl-min", accessTTL, &patch.AccessTokenTTLMin)
	applyVisitedInt(visited, "refresh-token-ttl-days", refreshTTL, &patch.RefreshTokenTTLDays)
	applyVisitedInt(visited, "cli-refresh-token-ttl-days", cliRefreshTTL, &patch.CLIRefreshTokenTTLDays)
	applyVisitedTrimmed(visited, "default-oauth-role", *defaultRole, &patch.DefaultOAuthRole)
	applyVisitedTrimmed(visited, "log-level", *logLevel, &patch.LogLevel)
	applyVisitedInt(visited, "webhook-retention-days", webhookRet, &patch.WebhookRetentionDays)
	applyVisitedInt(visited, "audit-retention-days", auditRet, &patch.AuditRetentionDays)
	applyVisitedInt(visited, "security-audit-retention-days", secAuditRet, &patch.SecurityAuditRetentionDays)
	applyVisitedTrimmed(visited, "update-channel", *updateChannel, &patch.UpdateChannel)
	applyVisitedTrimmed(visited, "notify-webhook-url", *notifyURL, &patch.NotifyWebhookURL)
	if visited["notify-webhook-secret"] {
		v := *notifySecret
		patch.NotifyWebhookSecret = &v
	}
	if *clearSecret {
		v := true
		patch.ClearNotifyWebhookSecret = &v
	}
	if visited["notify-events"] {
		list := splitCSV(*notifyEvents)
		patch.NotifyEvents = &list
	}
	return patch, *asJSON, nil
}

func applyVisitedInt(visited map[string]bool, name string, src *int, dst **int) {
	if visited[name] {
		*dst = src
	}
}

func applyVisitedTrimmed(visited map[string]bool, name, raw string, dst **string) {
	if visited[name] {
		v := strings.TrimSpace(raw)
		*dst = &v
	}
}

func runServerUpdate(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"info"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "info":
		return runServerUpdateInfo(ctx, cli, opts, args[1:], stdout, stderr, false)
	case "check":
		return runServerUpdateInfo(ctx, cli, opts, args[1:], stdout, stderr, true)
	case "apply":
		return runServerUpdateApply(ctx, cli, opts, args[1:], stdout, stderr)
	case "status":
		return runServerUpdateStatus(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown server-update subcommand %q (expected: info|check|apply|status)", args[0])
	}
}

func runServerUpdateInfo(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer, check bool) error {
	name := "server-update info"
	if check {
		name = "server-update check"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var (
		info generated.UpdateInfoResponse
		err  error
	)
	if check {
		info, err = cli.CheckSystemUpdate(ctx)
	} else {
		info, err = cli.GetSystemUpdate(ctx)
	}
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, info)
	}
	printServerUpdateInfo(stdout, info)
	return nil
}

func runServerUpdateApply(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("server-update apply", flag.ContinueOnError)
	fs.SetOutput(stderr)
	target := fs.String("target-version", "", "Optional verified release tag")
	forceBusy := fs.Bool("force-when-busy", false, "Apply even when active queue heads exist")
	cleanupStr := fs.String("cleanup-old-artifacts", "", "Override cleanup of old artifacts: true|false")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	req := generated.ApplyUpdateRequest{}
	if v := strings.TrimSpace(*target); v != "" {
		req.TargetVersion = &v
	}
	if *forceBusy {
		v := true
		req.ForceWhenBusy = &v
	}
	if err := parseOptionalBool(*cleanupStr, &req.CleanupOldArtifacts); err != nil {
		return fmt.Errorf("--cleanup-old-artifacts: %w", err)
	}
	op, err := cli.ApplySystemUpdate(ctx, req)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, op)
	}
	printServerUpdateStatus(stdout, op)
	return nil
}

func runServerUpdateStatus(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("server-update status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	op, err := cli.GetSystemUpdateStatus(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, op)
	}
	printServerUpdateStatus(stdout, op)
	return nil
}

func printServerUpdateInfo(w io.Writer, info generated.UpdateInfoResponse) {
	outf(w, "Server %s (commit=%s, channel=%s, executor=%s, can_apply=%v)\n",
		info.CurrentVersion, info.GitCommit, info.Channel, info.ExecutorMode, info.CanApply)
	if info.ExecutorVersion != nil && *info.ExecutorVersion != "" {
		drift := ""
		if info.ExecutorUpdateRecommended != nil && *info.ExecutorUpdateRecommended {
			drift = " [update recommended: docker compose --profile self-update pull mergerail-updater && docker compose --profile self-update up -d mergerail-updater]"
		}
		outf(w, "  executor_version=%s%s\n", *info.ExecutorVersion, drift)
	}
	outf(w, "  update_available=%v latest=%s verified=%v active_heads=%d\n",
		info.UpdateAvailable, strVal(info.LatestTag), info.ManifestVerified, info.ActiveHeads)
	if info.CheckError != nil && *info.CheckError != "" {
		outf(w, "  check_error: %s\n", *info.CheckError)
	}
	if info.Operation != nil && info.Operation.State != "" {
		printServerUpdateStatus(w, *info.Operation)
	}
}

func printServerUpdateStatus(w io.Writer, op generated.UpdateOperationStatus) {
	outf(w, "Update operation %s: state=%s progress=%d%% (%s -> %s) %s\n",
		op.OperationID, op.State, op.Progress, op.FromVersion, op.TargetVersion, op.Message)
	if op.Error != nil && *op.Error != "" {
		outf(w, "  error: %s\n", *op.Error)
	}
}
