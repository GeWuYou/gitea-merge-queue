package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func runAnalyticsFlakyJobs(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("analytics flaky-jobs", flag.ContinueOnError)
	fs.SetOutput(stderr)
	window := fs.String("window", "7d", "Time window: 24h, 7d, 30d, all")
	repo := fs.String("repo", "", "Optional owner/repo filter")
	limit := fs.Int("limit", 20, "Maximum flaky jobs to display (1..100)")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	res, err := cli.GetFlakyJobs(ctx, *window, *repo, *limit)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	if len(res.Jobs) == 0 {
		outf(stdout, "No flaky CI jobs observed in window %s.\n", res.Window)
		return nil
	}
	outf(stdout, "Flaky CI Jobs (%s):\n", res.Window)
	for _, j := range res.Jobs {
		outf(stdout, "  %-28s %-28s retries=%d failed=%d glob=%q last_seen=%s\n",
			j.RepoFullName, j.JobName, j.RetryCount, j.FailedCount, j.SuggestedGlob, j.LastSeenAt.Format("2006-01-02 15:04:05"))
	}
	return nil
}

func runPolicySimulate(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("policy simulate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	baseBranch := fs.String("base-branch", "", "Optional base branch filter")
	draftJSON := fs.String("draft-json", "", "Optional draft RepoOverride JSON object")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail policy simulate <owner/repo> [--base-branch BRANCH] [--draft-json JSON] [--json]")
	}
	owner, repo, err := parseRepoArg(fs.Arg(0))
	if err != nil {
		return err
	}
	req := generated.PolicySimulateRequest{
		Repo: owner + "/" + repo,
	}
	if b := strings.TrimSpace(*baseBranch); b != "" {
		req.BaseBranch = &b
	}
	if raw := strings.TrimSpace(*draftJSON); raw != "" {
		var draft generated.RepoOverride
		if err := json.Unmarshal([]byte(raw), &draft); err != nil {
			return fmt.Errorf("--draft-json: %w", err)
		}
		req.DraftOverride = &draft
	}
	res, err := cli.SimulatePolicy(ctx, req)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Policy Simulation for %s (base=%s, freeze=%v):\n", res.RepoFullName, res.BaseBranch, res.FreezeActive)
	outf(stdout, "  evaluated=%d eligible=%d rejected=%d batch_preview=%d\n",
		res.OpenPrsEvaluated, len(res.EligiblePrs), len(res.RejectedPrs), len(res.BatchPreview))
	for _, b := range res.BatchPreview {
		outf(stdout, "  batch [%s] base=%s prs=%v\n", b.CandidateKind, b.BaseBranch, b.MemberPrs)
	}
	return nil
}

func runWebhooks(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		return runWebhooksList(ctx, cli, opts, args[1:], stdout, stderr)
	case "get":
		return runWebhooksGet(ctx, cli, opts, args[1:], stdout, stderr)
	case "replay":
		return runWebhooksReplay(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown webhooks subcommand %q (expected: list|get|replay)", args[0])
	}
}

func runWebhooksList(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("webhooks list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "Optional repository filter")
	event := fs.String("event", "", "Optional webhook event filter")
	outcome := fs.String("outcome", "", "Optional outcome filter")
	limit := fs.Int("limit", 50, "Maximum rows (1..200)")
	offset := fs.Int("offset", 0, "Offset")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.ListWebhookDeliveries(ctx, railclient.WebhookDeliveryQuery{
		Repo:    *repo,
		Event:   *event,
		Outcome: *outcome,
		Limit:   *limit,
		Offset:  *offset,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	if len(res.Deliveries) == 0 {
		outln(stdout, "No webhook deliveries found.")
		return nil
	}
	for _, d := range res.Deliveries {
		outf(stdout, "#%-6d %-24s event=%-16s outcome=%-18s payload=%v at=%s\n",
			d.ID, strVal(d.RepoFullName), d.Event, d.Outcome, boolVal(d.HasPayload), d.CreatedAt.Format("2006-01-02 15:04:05"))
	}
	return nil
}

func runWebhooksGet(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("webhooks get", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail webhooks get <id> [--json]")
	}
	id, err := strconv.ParseInt(strings.TrimSpace(fs.Arg(0)), 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("invalid webhook delivery id %q", fs.Arg(0))
	}
	res, err := cli.GetWebhookDelivery(ctx, id)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Webhook Delivery #%d: repo=%s event=%s outcome=%s message=%q\n",
		res.ID, strVal(res.RepoFullName), res.Event, res.Outcome, res.Message)
	if res.PayloadJSON != nil && *res.PayloadJSON != "" {
		outf(stdout, "Payload:\n%s\n", *res.PayloadJSON)
	}
	return nil
}

func runWebhooksReplay(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("webhooks replay", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail webhooks replay <id> [--json]")
	}
	id, err := strconv.ParseInt(strings.TrimSpace(fs.Arg(0)), 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("invalid webhook delivery id %q", fs.Arg(0))
	}
	res, err := cli.ReplayWebhookDelivery(ctx, id)
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}

func runTokensRotate(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("tokens rotate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail tokens rotate <id> [--json]")
	}
	id := strings.TrimSpace(fs.Arg(0))
	if id == "" {
		return fmt.Errorf("invalid token id %q", fs.Arg(0))
	}
	res, err := cli.RotateAPIToken(ctx, id)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Rotated token -> %s (%s, role=%s)\nToken (shown once): %s\n", res.Token.ID, res.Token.Name, res.Token.Role, res.PlainToken)
	return nil
}

func runSystem(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"backups"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "backups":
		return runSettingsBackups(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown system subcommand %q (expected: backups)", args[0])
	}
}

func runSettingsBackups(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("system backups", flag.ContinueOnError)
	fs.SetOutput(stderr)
	verify := fs.Bool("verify", false, "Run PRAGMA quick_check integrity verification on each backup")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := cli.ListSystemBackups(ctx, *verify)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	if len(res.Backups) == 0 {
		outf(stdout, "No backups found in %s.\n", res.BackupDir)
		return nil
	}
	outf(stdout, "Backups in %s:\n", res.BackupDir)
	for _, b := range res.Backups {
		outf(stdout, "  %-36s kind=%-12s size=%-10d check=%-7s modified=%s\n",
			b.Name, b.Kind, b.SizeBytes, b.QuickCheck, b.ModifiedAt.Format("2006-01-02 15:04:05"))
	}
	return nil
}

func runDiagnoseBundle(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("diagnose bundle", flag.ContinueOnError)
	fs.SetOutput(stderr)
	window := fs.String("window", "7d", "Time window: 24h, 7d, 30d, all")
	repo := fs.String("repo", "", "Optional owner/repo filter")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	var req generated.DiagnosticsBundleRequest
	if w := strings.TrimSpace(*window); w != "" {
		v := generated.DiagnosticsBundleRequestWindow(w)
		req.Window = &v
	}
	if r := strings.TrimSpace(*repo); r != "" {
		req.Repo = &r
	}
	res, err := cli.CreateDiagnosticsBundle(ctx, req)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Diagnostics Bundle (version=%s, window=%s, redacted=%v): recommendations=%d flaky_jobs=%d recent_events=%d\n",
		res.Version, res.Window, res.Redacted, len(res.DiagnosticBrief.Recommendations), len(res.FlakyJobs.Jobs), len(res.RecentEvents))
	return nil
}
