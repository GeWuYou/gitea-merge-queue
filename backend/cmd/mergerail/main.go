package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/cliupdate"
	"github.com/GeWuYou/mergerail/internal/mcpserver"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

var (
	version   = "dev"
	gitCommit = "unknown"
	buildTime = "unknown"
)

type globalOpts struct {
	URL     string
	Token   string
	JSONOut bool
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	var opts globalOpts
	var showVersion bool
	// Extract leading global flags before subcommand.
	fs := flag.NewFlagSet("mergerail", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.URL, "url", "", "Merge Queue server base URL (or MERGERAIL_URL)")
	fs.StringVar(&opts.Token, "token", "", "API token or admin token (or MERGERAIL_TOKEN)")
	fs.BoolVar(&opts.JSONOut, "json", false, "Output raw JSON")
	fs.BoolVar(&showVersion, "version", false, "Show build version")
	fs.BoolVar(&showVersion, "v", false, "Show build version (shorthand)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printUsage(stdout)
			return nil
		}
		return err
	}
	if showVersion {
		return runVersion(opts, nil, stdout, stderr)
	}
	rest := fs.Args()
	if len(rest) == 0 {
		printUsage(stdout)
		return nil
	}

	cmd := rest[0]
	subArgs := rest[1:]

	var notifier *cliupdate.NotifierHandle
	if shouldCheckUpdatesInBackground(cmd, opts.JSONOut, subArgs, stderr) {
		notifier = cliupdate.StartBackgroundCheck(ctx, cliupdate.NotifierOptions{
			CurrentVersion:    version,
			Repo:              firstNonEmptyCLI(os.Getenv("MERGERAIL_UPDATE_REPO"), cliupdate.DefaultRepo),
			GitHubAPIBase:     updateAPIBase,
			AllowInsecureHTTP: updateAllowInsecureHTTP,
			IsTTY:             true,
		})
	}

	err := dispatchCommand(ctx, opts, cmd, subArgs, stdout, stderr)
	if errors.Is(err, flag.ErrHelp) {
		if notifier != nil {
			_ = notifier.WaitNotice()
		}
		return nil
	}
	if notifier != nil {
		notice := notifier.WaitNotice()
		if err == nil && notice != "" {
			outf(stderr, "\n%s", notice)
		}
	}
	return err
}

func dispatchCommand(ctx context.Context, opts globalOpts, cmd string, subArgs []string, stdout, stderr io.Writer) error {
	switch cmd {
	case "version", "--version", "-v":
		return runVersion(opts, subArgs, stdout, stderr)
	case "help", "-h", "--help":
		return runHelp(ctx, opts, subArgs, stdout, stderr)
	case "update", "upgrade", "self-update":
		return runUpdate(ctx, opts, subArgs, stdout, stderr)
	case "completion":
		return runCompletion(subArgs, stdout, stderr)
	case "auth":
		return runAuth(ctx, opts, subArgs, stdout, stderr)
	case "mcp":
		return runMCP(ctx, opts, subArgs, stderr)
	case "diagnose":
		return runDiagnose(ctx, opts, subArgs, stdout, stderr)
	case "overview":
		return runOverview(ctx, opts, subArgs, stdout, stderr)
	case "analytics":
		return runAnalytics(ctx, opts, subArgs, stdout, stderr)
	case "queues":
		return runQueues(ctx, opts, subArgs, stdout, stderr)
	case "repos":
		return runRepos(ctx, opts, subArgs, stdout, stderr)
	case "policy":
		return runPolicy(ctx, opts, subArgs, stdout, stderr)
	case "pools":
		return runPools(ctx, opts, subArgs, stdout, stderr)
	case "events":
		return runEvents(ctx, opts, subArgs, stdout, stderr)
	case "tokens":
		return runTokens(ctx, opts, subArgs, stdout, stderr)
	case "passkeys":
		return runPasskeys(ctx, opts, subArgs, stdout, stderr)
	default:
		return fmt.Errorf("unknown command %q (run `mergerail help`)", cmd)
	}
}

func runVersion(opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, map[string]string{
			"version":    version,
			"git_commit": gitCommit,
			"build_time": buildTime,
		})
	}
	_, err := fmt.Fprintf(stdout, "mergerail %s (commit=%s, built=%s)\n", version, gitCommit, buildTime)
	return err
}

func runHelp(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printUsage(stdout)
		return nil
	}
	switch args[0] {
	case "auth":
		outln(stdout, "Usage: mergerail auth <login|status|logout> [flags]\nRun `mergerail auth login --help` for login options.")
		return nil
	case "queues":
		outln(stdout, "Usage: mergerail queues <list|history|diagnose|reconcile-all|reconcile|pause|resume|abort-batch|retry|promote|eject> [args...]")
		return nil
	case "repos":
		outln(stdout, "Usage: mergerail repos <list|available|link|unlink|sync-labels|enable-batch-prereqs> [args...]")
		return nil
	case "policy":
		outln(stdout, "Usage: mergerail policy <get|set|repo> [args...]")
		return nil
	case "pools":
		outln(stdout, "Usage: mergerail pools <list|upsert|delete> [args...]")
		return nil
	case "tokens":
		outln(stdout, "Usage: mergerail tokens <list|create|revoke> [args...]")
		return nil
	case "passkeys":
		outln(stdout, "Usage: mergerail passkeys <list|delete> [args...]")
		return nil
	case "completion":
		printCompletionUsage(stdout)
		return nil
	case "update", "upgrade", "self-update", "diagnose", "overview", "analytics", "events", "mcp", "version":
		err := dispatchCommand(ctx, opts, args[0], []string{"--help"}, stdout, stdout)
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	default:
		printUsage(stdout)
		return nil
	}
}

func shouldCheckUpdatesInBackground(cmd string, jsonFlag bool, subArgs []string, stderr io.Writer) bool {
	if jsonFlag || !isTerminalWriter(stderr) {
		return false
	}
	switch cmd {
	case "mcp", "update", "upgrade", "self-update", "version", "--version", "-v", "help", "-h", "--help", "completion":
		return false
	}
	for _, a := range subArgs {
		if a == "--json" || a == "-json" || a == "-h" || a == "--help" {
			return false
		}
	}
	return true
}

func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func makeClient(opts globalOpts) (*railclient.Client, error) {
	return railclient.ResolveClient(opts.URL, opts.Token)
}

func runAuth(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mergerail auth <login|status|logout>")
	}
	switch args[0] {
	case "login":
		return runAuthLogin(ctx, opts, args[1:], stdout, stderr)
	case "status":
		return runAuthStatus(ctx, opts, args[1:], stdout, stderr)
	case "logout":
		return runAuthLogout(ctx, opts, stdout)
	default:
		return fmt.Errorf("unknown auth subcommand %q", args[0])
	}
}

func runMCP(ctx context.Context, opts globalOpts, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.URL, "url", opts.URL, "Merge Queue server URL (or MERGERAIL_URL)")
	fs.StringVar(&opts.Token, "token", opts.Token, "API token (or MERGERAIL_TOKEN)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	srv := mcpserver.New(cli, version)
	return srv.Serve(ctx, os.Stdin, os.Stdout)
}

func runDiagnose(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("diagnose", flag.ContinueOnError)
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
	brief, err := cli.DiagnosticBrief(ctx, *window, *repo)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, brief)
	}
	outf(stdout, "MergeRail %s (%s:%s, bot=%s, window=%s)\n", brief.Version, brief.ForgeType, brief.ForgeURL, brief.BotLogin, brief.Window)
	outf(stdout, "Policy v%d: enabled=%v dry_run=%v enrollment=%s batch=%v cancel_queued_pr_ci=%v\n",
		brief.GlobalPolicy.Version, brief.GlobalPolicy.Enabled, brief.GlobalPolicy.DryRun, brief.GlobalPolicy.EnrollmentMode,
		boolVal(brief.GlobalPolicy.BatchEnabled), boolVal(brief.GlobalPolicy.CancelQueuedPrCi))
	outf(stdout, "Summary: merged_by_queue=%d merged_externally=%d ejected=%d branch_updates=%d cancelled_ci=%d\n",
		brief.AnalyticsSummary.MergedByQueue, brief.AnalyticsSummary.MergedExternally,
		brief.AnalyticsSummary.EjectedTotal, brief.AnalyticsSummary.BranchUpdates, brief.AnalyticsSummary.CancelledMainCi)
	if len(brief.Recommendations) == 0 {
		outln(stdout, "\nRecommendations: none (configuration looks healthy)")
	} else {
		outf(stdout, "\nRecommendations (%d):\n", len(brief.Recommendations))
		for _, r := range brief.Recommendations {
			scope := ""
			if r.Repo != nil && *r.Repo != "" {
				scope = " [" + *r.Repo + "]"
			}
			outf(stdout, "  [%s]%s %s (%s)\n    %s\n    -> %s\n", strings.ToUpper(string(r.Severity)), scope, r.Title, r.Code, r.Message, r.SuggestedAction)
		}
	}
	return nil
}

func runOverview(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("overview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	ov, err := cli.Overview(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, ov)
	}
	outf(stdout, "Version: %s | Forge: %s (%s) | Bot: %s\n", ov.Version, ov.ForgeType, ov.ForgeURL, ov.BotLogin)
	outf(stdout, "Global: enabled=%v dry_run=%v | Active=%d Queued=%d | 24h Merged=%d Ejected=%d\n",
		ov.GlobalEnabled, ov.GlobalDryRun, ov.ActiveHeads, ov.TotalQueued, ov.Merged24H, ov.Ejected24H)
	for _, p := range ov.Pools {
		outf(stdout, "Pool %-12s enabled=%-5v active=%d/%d queued=%d patterns=%s\n",
			p.Name, p.Enabled, p.ActiveCount, p.MaxActive, p.QueuedCount, strings.Join(p.RepoPatterns, ","))
	}
	return nil
}

func runAnalytics(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("analytics", flag.ContinueOnError)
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
	res, err := cli.Analytics(ctx, *window, *repo)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Analytics (%s): merged_by_queue=%d merged_externally=%d ejected=%d updates=%d cancelled_ci=%d\n",
		res.Window, res.Summary.MergedByQueue, res.Summary.MergedExternally, res.Summary.EjectedTotal, res.Summary.BranchUpdates, res.Summary.CancelledMainCi)
	for _, r := range res.Repos {
		outf(stdout, "  %-30s pool=%-10s mode=%-10s active=%d queued=%d merged=%d ext=%d ejected=%d\n",
			r.RepoFullName, r.PoolName, r.EnrollmentMode, r.ActiveCount, r.QueuedCount, r.MergedByQueue, r.MergedExternally, r.Ejected)
	}
	return nil
}

func runQueues(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("queues list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		res, err := cli.ListQueues(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, res)
		}
		for _, q := range res.Queues {
			outf(stdout, "%s (pool=%s, mode=%s, paused=%v, batch=%v): %d item(s)\n",
				q.RepoFullName, q.PoolName, q.EnrollmentMode, q.Paused, boolVal(q.BatchEnabled), len(q.Items))
			for _, it := range q.Items {
				outf(stdout, "  #%-4d %-14s %-20s %s\n", it.PrNumber, it.State, strVal(it.Author), it.Title)
			}
		}
		return nil
	case "diagnose":
		fs := flag.NewFlagSet("queues diagnose", flag.ContinueOnError)
		fs.SetOutput(stderr)
		attempt := fs.Int64("attempt-id", 0, "Inspect the exact queue attempt ID from history")
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 2 || *attempt < 0 {
			return fmt.Errorf("usage: mergerail queues diagnose [--attempt-id ID] [--json] <owner/repo> <pr>")
		}
		owner, repo, err := parseRepoArg(fs.Arg(0))
		if err != nil {
			return err
		}
		pr, err := strconv.Atoi(fs.Arg(1))
		if err != nil || pr < 1 {
			return fmt.Errorf("pr must be a positive integer")
		}
		result, err := cli.QueueItemDiagnostics(ctx, owner, repo, pr, *attempt)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, result)
		}
		printQueueItemDiagnostics(stdout, result)
		return nil
	case "history":
		fs := flag.NewFlagSet("queues history", flag.ContinueOnError)
		fs.SetOutput(stderr)
		repo := fs.String("repo", "", "Filter owner/repo")
		state := fs.String("state", "", "Filter MERGED|EJECTED|REMOVED")
		limit := fs.Int("limit", 25, "Limit")
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		res, err := cli.ListQueueHistory(ctx, *repo, *state, *limit, 0)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, res)
		}
		outf(stdout, "History (%d / %d):\n", len(res.Items), res.Total)
		for _, it := range res.Items {
			outf(stdout, "  %-28s #%-4d %-8s merged_by_queue=%-5v %s\n",
				it.RepoFullName, it.PrNumber, it.State, it.MergedByQueue, it.Title)
		}
		return nil
	case "reconcile-all":
		res, err := cli.ReconcileAll(ctx)
		if err != nil {
			return err
		}
		return outputAction(stdout, opts.JSONOut, res)
	case "reconcile", "pause", "resume", "abort-batch":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail queues %s <owner/repo>", args[0])
		}
		owner, repo, err := parseRepoArg(args[1])
		if err != nil {
			return err
		}
		var res generated.ActionResult
		switch args[0] {
		case "reconcile":
			res, err = cli.ReconcileRepo(ctx, owner, repo)
		case "pause":
			res, err = cli.PauseRepo(ctx, owner, repo)
		case "resume":
			res, err = cli.ResumeRepo(ctx, owner, repo)
		case "abort-batch":
			res, err = cli.AbortRepoBatch(ctx, owner, repo)
		}
		if err != nil {
			return err
		}
		return outputAction(stdout, opts.JSONOut, res)
	case "retry", "promote", "eject":
		if len(args) < 3 {
			return fmt.Errorf("usage: mergerail queues %s <owner/repo> <pr> [--reason ...]", args[0])
		}
		owner, repo, err := parseRepoArg(args[1])
		if err != nil {
			return err
		}
		pr, err := strconv.Atoi(args[2])
		if err != nil || pr <= 0 {
			return fmt.Errorf("invalid PR number %q", args[2])
		}
		fs := flag.NewFlagSet("queues "+args[0], flag.ContinueOnError)
		fs.SetOutput(stderr)
		reason := fs.String("reason", "", "Ejection reason")
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[3:]); err != nil {
			return err
		}
		var res generated.ActionResult
		switch args[0] {
		case "retry":
			res, err = cli.RetryPR(ctx, owner, repo, pr)
		case "promote":
			res, err = cli.PromotePR(ctx, owner, repo, pr)
		case "eject":
			res, err = cli.EjectPR(ctx, owner, repo, pr, *reason)
		}
		if err != nil {
			return err
		}
		return outputAction(stdout, *asJSON, res)
	default:
		return fmt.Errorf("unknown queues subcommand %q", args[0])
	}
}

func printQueueItemDiagnostics(w io.Writer, result generated.QueueItemDiagnostics) {
	outf(w, "%s #%d (attempt %d): %s / %s\n", result.RepoFullName, result.PrNumber, result.AttemptID, result.State, result.Reason)
	outf(w, "Observed %s\n", result.ObservedAt.Format(time.RFC3339))
	if result.Since != nil {
		outf(w, "Since %s\n", result.Since.Format(time.RFC3339))
	}
	if result.Dependencies != nil {
		outf(w, "Recorded dependencies: %v\n", *result.Dependencies)
	}
	if result.CandidateSha != nil {
		outf(w, "Candidate: %s\n", *result.CandidateSha)
	}
	for _, evidence := range result.Evidence {
		outf(w, "  %s — %s", evidence.Kind, evidence.Message)
		if evidence.URL != nil {
			outf(w, " (%s)", *evidence.URL)
		}
		outln(w, "")
	}
	outf(w, "Next: %s\n", result.NextAction)
}

func runRepos(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("repos list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		res, err := cli.ListRepos(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, res)
		}
		for _, r := range res.Repos {
			outf(stdout, "%-30s managed=%-5v bp=%-5v outdated_blk=%-5v batch_ok=%-5v pool=%s\n",
				r.FullName, r.Managed, r.HasBranchProtection, r.BlockOnOutdatedBranch, boolVal(r.BatchCompatible), r.PoolName)
		}
		return nil
	case "available":
		fs := flag.NewFlagSet("repos available", flag.ContinueOnError)
		fs.SetOutput(stderr)
		q := fs.String("query", "", "Substring search filter")
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		res, err := cli.ListAvailableRepos(ctx, *q)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, res)
		}
		outf(stdout, "Bot: %s | OAuth discovery: %v | Repos: %d\n", res.BotLogin, res.OauthTokenAvailable, len(res.Repos))
		for _, r := range res.Repos {
			outf(stdout, "  %-32s managed=%-5v bot_access=%-5v private=%-5v branch=%s\n",
				r.FullName, r.Managed, r.BotAccessible, r.Private, r.DefaultBranch)
		}
		return nil
	case "link":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail repos link <owner/repo> [flags]")
		}
		owner, repo, err := parseRepoArg(args[1])
		if err != nil {
			return err
		}
		fs := flag.NewFlagSet("repos link", flag.ContinueOnError)
		fs.SetOutput(stderr)
		grantBot := fs.Bool("grant-bot", true, "Grant bot collaborator access via OAuth if needed")
		botPerm := fs.String("bot-permission", "admin", "Bot collaborator permission: write|admin")
		enroll := fs.String("enrollment-mode", "", "Optional override: label|auto_ready")
		pool := fs.String("pool", "", "Optional runner pool name")
		dryRun := fs.String("dry-run", "", "Optional dry-run override: true|false")
		syncLabels := fs.Bool("sync-labels", false, "Create standard merge queue labels")
		enableBatch := fs.Bool("enable-batch-prereqs", false, "Enable FF-only + manual merge settings")
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		bp := generated.LinkRepoRequestBotPermission(*botPerm)
		req := generated.LinkRepoRequest{
			GrantBotCollaborator:     grantBot,
			BotPermission:            &bp,
			SyncLabels:               syncLabels,
			EnableBatchPrerequisites: enableBatch,
		}
		if strings.TrimSpace(*enroll) != "" {
			em := generated.LinkRepoRequestEnrollmentMode(strings.TrimSpace(*enroll))
			req.EnrollmentMode = &em
		}
		if strings.TrimSpace(*pool) != "" {
			p := strings.TrimSpace(*pool)
			req.PoolName = &p
		}
		if strings.TrimSpace(*dryRun) != "" {
			b, bErr := strconv.ParseBool(strings.TrimSpace(*dryRun))
			if bErr != nil {
				return fmt.Errorf("invalid --dry-run value: %w", bErr)
			}
			req.DryRun = &b
		}
		res, err := cli.LinkRepo(ctx, owner, repo, req)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, res)
		}
		outf(stdout, "Linked %s (managed=%v, bot_granted=%v, batch_prereqs=%v, labels_created=%d)\n",
			res.RepoFullName, res.Managed, res.BotCollaboratorGranted, res.BatchPrerequisitesEnabled, len(res.LabelsCreated))
		for _, w := range res.Warnings {
			outf(stdout, "  warning: %s\n", w)
		}
		return nil
	case "unlink":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail repos unlink <owner/repo>")
		}
		owner, repo, err := parseRepoArg(args[1])
		if err != nil {
			return err
		}
		res, err := cli.UnlinkRepo(ctx, owner, repo)
		if err != nil {
			return err
		}
		return outputAction(stdout, opts.JSONOut, res)
	case "sync-labels":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail repos sync-labels <owner/repo>")
		}
		owner, repo, err := parseRepoArg(args[1])
		if err != nil {
			return err
		}
		res, err := cli.SyncRepoLabels(ctx, owner, repo)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return writeJSON(stdout, res)
		}
		outf(stdout, "Labels synced: created=%v existing=%v\n", res.Created, res.Existing)
		return nil
	case "enable-batch-prereqs":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail repos enable-batch-prereqs <owner/repo>")
		}
		owner, repo, err := parseRepoArg(args[1])
		if err != nil {
			return err
		}
		res, err := cli.EnableRepoBatchPrerequisites(ctx, owner, repo)
		if err != nil {
			return err
		}
		return outputAction(stdout, opts.JSONOut, res)
	default:
		return fmt.Errorf("unknown repos subcommand %q", args[0])
	}
}

func runPolicy(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"get"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "get":
		fs := flag.NewFlagSet("policy get", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		gp, err := cli.GetGlobalPolicy(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, gp)
		}
		outf(stdout, "Global Policy v%d:\n", gp.Version)
		outf(stdout, "  enabled=%v dry_run=%v enrollment=%s merge_method=%s update_style=%s\n",
			gp.Enabled, gp.DryRun, gp.EnrollmentMode, gp.MergeMethod, gp.UpdateStyle)
		outf(stdout, "  batch_enabled=%v batch_max_size=%d batch_min_wait_sec=%d\n",
			boolVal(gp.BatchEnabled), intVal(gp.BatchMaxSize), intVal(gp.BatchMinWaitSec))
		outf(stdout, "  cancel_superseded_main_ci=%v cancel_queued_pr_ci=%v\n",
			gp.CancelSupersededMainCi, boolVal(gp.CancelQueuedPrCi))
		outf(stdout, "  repo_allowlist=%v repo_denylist=%v\n", gp.RepoAllowlist, gp.RepoDenylist)
		return nil
	case "set":
		fs := flag.NewFlagSet("policy set", flag.ContinueOnError)
		fs.SetOutput(stderr)
		enabled := fs.String("enabled", "", "true|false")
		dryRun := fs.String("dry-run", "", "true|false")
		enrollment := fs.String("enrollment-mode", "", "label|auto_ready")
		mergeMethod := fs.String("merge-method", "", "auto|merge|squash|rebase")
		updateStyle := fs.String("update-style", "", "merge|rebase")
		cancelMain := fs.String("cancel-superseded-main-ci", "", "true|false")
		cancelQueued := fs.String("cancel-queued-pr-ci", "", "true|false")
		batchEnabled := fs.String("batch-enabled", "", "true|false")
		batchMax := fs.Int("batch-max-size", 0, "2..10")
		batchWait := fs.Int("batch-min-wait", -1, "0..300")
		batchFallback := fs.String("batch-fallback", "", "bisect|serial")
		batchStyle := fs.String("batch-commit-style", "", "merge|squash")
		allowCSV := fs.String("repo-allowlist", "", "Comma-separated repo patterns (replaces allowlist)")
		denyCSV := fs.String("repo-denylist", "", "Comma-separated repo patterns (replaces denylist)")
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		var patch railclient.PolicyPatch
		if err := parseOptionalBool(*enabled, &patch.Enabled); err != nil {
			return fmt.Errorf("--enabled: %w", err)
		}
		if err := parseOptionalBool(*dryRun, &patch.DryRun); err != nil {
			return fmt.Errorf("--dry-run: %w", err)
		}
		if err := parseOptionalBool(*cancelMain, &patch.CancelSupersededMainCI); err != nil {
			return fmt.Errorf("--cancel-superseded-main-ci: %w", err)
		}
		if err := parseOptionalBool(*cancelQueued, &patch.CancelQueuedPRCI); err != nil {
			return fmt.Errorf("--cancel-queued-pr-ci: %w", err)
		}
		if err := parseOptionalBool(*batchEnabled, &patch.BatchEnabled); err != nil {
			return fmt.Errorf("--batch-enabled: %w", err)
		}
		if *enrollment != "" {
			patch.EnrollmentMode = enrollment
		}
		if *mergeMethod != "" {
			patch.MergeMethod = mergeMethod
		}
		if *updateStyle != "" {
			patch.UpdateStyle = updateStyle
		}
		if *batchMax > 0 {
			patch.BatchMaxSize = batchMax
		}
		if *batchWait >= 0 {
			patch.BatchMinWaitSec = batchWait
		}
		if *batchFallback != "" {
			patch.BatchFallbackStrategy = batchFallback
		}
		if *batchStyle != "" {
			patch.BatchCommitStyle = batchStyle
		}
		if *allowCSV != "" {
			list := splitCSV(*allowCSV)
			patch.RepoAllowlist = &list
		}
		if *denyCSV != "" {
			list := splitCSV(*denyCSV)
			patch.RepoDenylist = &list
		}
		saved, err := cli.PatchGlobalPolicy(ctx, patch)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, saved)
		}
		outf(stdout, "Saved global policy v%d (enabled=%v, dry_run=%v, batch=%v, cancel_queued_pr_ci=%v)\n",
			saved.Version, saved.Enabled, saved.DryRun, boolVal(saved.BatchEnabled), boolVal(saved.CancelQueuedPrCi))
		return nil
	case "repo":
		return runPolicyRepo(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown policy subcommand %q (expected: get|set|repo)", args[0])
	}
}

func runPolicyRepo(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("policy repo list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		res, err := cli.ListRepoOverrides(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, res)
		}
		if len(res.Overrides) == 0 {
			outln(stdout, "No repository policy overrides configured.")
			return nil
		}
		for _, ov := range res.Overrides {
			outf(stdout, "%-30s paused=%-5v mode=%-10s merge=%-6s del_branch=%-12s ci_timeout=%dm batch=%v(max=%d)\n",
				ov.RepoFullName, ov.Paused, strVal(ov.EnrollmentMode), strVal(ov.MergeMethod),
				strVal(ov.DeleteBranchAfterMerge), intVal(ov.CiTimeoutMin), boolVal(ov.BatchEnabled), intVal(ov.BatchMaxSize))
		}
		return nil
	case "get":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail policy repo get <owner/repo> [--json]")
		}
		owner, repo, err := parseRepoArg(args[1])
		if err != nil {
			return err
		}
		fs := flag.NewFlagSet("policy repo get", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		res, err := cli.ListRepoOverrides(ctx)
		if err != nil {
			return err
		}
		target := owner + "/" + repo
		for _, ov := range res.Overrides {
			if strings.EqualFold(ov.RepoFullName, target) {
				if *asJSON {
					return writeJSON(stdout, ov)
				}
				outf(stdout, "Repo Override %s:\n", ov.RepoFullName)
				outf(stdout, "  paused=%v dry_run=%v enrollment=%s merge_method=%s update_style=%s delete_branch=%s\n",
					ov.Paused, boolVal(ov.DryRun), strVal(ov.EnrollmentMode), strVal(ov.MergeMethod),
					strVal(ov.UpdateStyle), strVal(ov.DeleteBranchAfterMerge))
				outf(stdout, "  ci_timeout_min=%d cancel_main_ci=%v cancel_queued_pr_ci=%v batch=%v max=%d min_wait=%d fallback=%s style=%s\n",
					intVal(ov.CiTimeoutMin), boolVal(ov.CancelSupersededMainCi), boolVal(ov.CancelQueuedPrCi),
					boolVal(ov.BatchEnabled), intVal(ov.BatchMaxSize), intVal(ov.BatchMinWaitSec),
					strVal(ov.BatchFallbackStrategy), strVal(ov.BatchCommitStyle))
				return nil
			}
		}
		return fmt.Errorf("no repository override found for %s", target)
	case "set":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail policy repo set <owner/repo> [flags]")
		}
		owner, repo, err := parseRepoArg(args[1])
		if err != nil {
			return err
		}
		fs := flag.NewFlagSet("policy repo set", flag.ContinueOnError)
		fs.SetOutput(stderr)
		paused := fs.String("paused", "", "true|false")
		dryRun := fs.String("dry-run", "", "true|false")
		enrollment := fs.String("enrollment-mode", "", "label|auto_ready")
		mergeMethod := fs.String("merge-method", "", "auto|merge|squash|rebase|rebase-merge|fast-forward-only")
		updateStyle := fs.String("update-style", "", "merge|rebase")
		deleteBranch := fs.String("delete-branch", "", "repo_default|true|false")
		requiredChecks := fs.String("required-checks-mode", "", "branch_protection|explicit|any_success")
		explicitChecks := fs.String("explicit-checks", "", "Comma-separated required check contexts")
		onActivePush := fs.String("on-active-push", "", "reverify|requeue_tail|eject")
		ciTimeout := fs.Int("ci-timeout-min", 0, "CI watchdog timeout in minutes (1..360)")
		cancelMain := fs.String("cancel-superseded-main-ci", "", "true|false")
		cancelQueued := fs.String("cancel-queued-pr-ci", "", "true|false")
		mainWorkflows := fs.String("superseded-main-workflows", "", "Comma-separated workflow filenames")
		batchEnabled := fs.String("batch-enabled", "", "true|false")
		batchMax := fs.Int("batch-max-size", 0, "2..10")
		batchWait := fs.Int("batch-min-wait", -1, "0..300")
		batchFallback := fs.String("batch-fallback", "", "bisect|serial")
		batchStyle := fs.String("batch-commit-style", "", "merge|squash")
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		var patch railclient.RepoOverridePatch
		if err := parseOptionalBool(*paused, &patch.Paused); err != nil {
			return fmt.Errorf("--paused: %w", err)
		}
		if err := parseOptionalBool(*dryRun, &patch.DryRun); err != nil {
			return fmt.Errorf("--dry-run: %w", err)
		}
		if err := parseOptionalBool(*cancelMain, &patch.CancelSupersededMainCI); err != nil {
			return fmt.Errorf("--cancel-superseded-main-ci: %w", err)
		}
		if err := parseOptionalBool(*cancelQueued, &patch.CancelQueuedPRCI); err != nil {
			return fmt.Errorf("--cancel-queued-pr-ci: %w", err)
		}
		if err := parseOptionalBool(*batchEnabled, &patch.BatchEnabled); err != nil {
			return fmt.Errorf("--batch-enabled: %w", err)
		}
		if *enrollment != "" {
			patch.EnrollmentMode = enrollment
		}
		if *mergeMethod != "" {
			patch.MergeMethod = mergeMethod
		}
		if *updateStyle != "" {
			patch.UpdateStyle = updateStyle
		}
		if *deleteBranch != "" {
			patch.DeleteBranchAfterMerge = deleteBranch
		}
		if *requiredChecks != "" {
			patch.RequiredChecksMode = requiredChecks
		}
		if *explicitChecks != "" {
			list := splitCSV(*explicitChecks)
			patch.ExplicitRequiredChecks = &list
		}
		if *onActivePush != "" {
			patch.OnActivePush = onActivePush
		}
		if *ciTimeout > 0 {
			patch.CITimeoutMin = ciTimeout
		}
		if *mainWorkflows != "" {
			list := splitCSV(*mainWorkflows)
			patch.SupersededMainWorkflows = &list
		}
		if *batchMax > 0 {
			patch.BatchMaxSize = batchMax
		}
		if *batchWait >= 0 {
			patch.BatchMinWaitSec = batchWait
		}
		if *batchFallback != "" {
			patch.BatchFallbackStrategy = batchFallback
		}
		if *batchStyle != "" {
			patch.BatchCommitStyle = batchStyle
		}
		saved, err := cli.PatchRepoOverride(ctx, owner, repo, patch)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, saved)
		}
		outf(stdout, "Saved repo override for %s (mode=%s, merge=%s, delete_branch=%s, ci_timeout=%dm, batch=%v)\n",
			saved.RepoFullName, strVal(saved.EnrollmentMode), strVal(saved.MergeMethod),
			strVal(saved.DeleteBranchAfterMerge), intVal(saved.CiTimeoutMin), boolVal(saved.BatchEnabled))
		return nil
	case "delete":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail policy repo delete <owner/repo> [--json]")
		}
		owner, repo, err := parseRepoArg(args[1])
		if err != nil {
			return err
		}
		fs := flag.NewFlagSet("policy repo delete", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		res, err := cli.DeleteRepoOverride(ctx, owner, repo)
		if err != nil {
			return err
		}
		return outputAction(stdout, *asJSON, res)
	default:
		return fmt.Errorf("unknown policy repo subcommand %q (expected: list|get|set|delete)", args[0])
	}
}

func runPools(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("pools list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		res, err := cli.ListRunnerPools(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, res)
		}
		for _, p := range res.Pools {
			outf(stdout, "%-16s enabled=%-5v max_active=%d patterns=%v\n", p.Name, p.Enabled, p.MaxActive, p.RepoPatterns)
		}
		return nil
	case "upsert":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail pools upsert <name> --max-active N [--enabled=true] [--patterns a/b,c/*]")
		}
		name := args[1]
		fs := flag.NewFlagSet("pools upsert", flag.ContinueOnError)
		fs.SetOutput(stderr)
		maxActive := fs.Int("max-active", 1, "Maximum concurrent active pipelines")
		enabled := fs.Bool("enabled", true, "Pool enabled")
		patterns := fs.String("patterns", "*", "Comma-separated repo patterns")
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		saved, err := cli.UpsertRunnerPool(ctx, name, generated.RunnerPool{
			Name:         name,
			MaxActive:    *maxActive,
			Enabled:      *enabled,
			RepoPatterns: splitCSV(*patterns),
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, saved)
		}
		outf(stdout, "Saved pool %q (max_active=%d, enabled=%v, patterns=%v)\n", saved.Name, saved.MaxActive, saved.Enabled, saved.RepoPatterns)
		return nil
	case "delete":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail pools delete <name>")
		}
		res, err := cli.DeleteRunnerPool(ctx, args[1])
		if err != nil {
			return err
		}
		return outputAction(stdout, opts.JSONOut, res)
	default:
		return fmt.Errorf("unknown pools subcommand %q", args[0])
	}
}

func runEvents(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 && args[0] == "list" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("events", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "Filter owner/repo")
	pr := fs.Int("pr", 0, "Filter PR number")
	kind := fs.String("kind", "", "Filter event kind")
	limit := fs.Int("limit", 30, "Limit")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	res, err := cli.ListEvents(ctx, *repo, *kind, *pr, *limit, 0)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	for _, ev := range res.Events {
		outf(stdout, "%s  %-22s %-24s #%-4d %s\n",
			ev.CreatedAt.Format("2006-01-02 15:04:05"), ev.Kind, ev.RepoFullName, ev.PrNumber, ev.Message)
	}
	return nil
}

func runTokens(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("tokens list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		res, err := cli.ListAPITokens(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, res)
		}
		for _, t := range res.Tokens {
			status := "active"
			if t.RevokedAt != nil {
				status = "revoked"
			}
			outf(stdout, "#%-3d %-24s role=%-8s prefix=%-12s status=%-7s scopes=%v\n",
				t.ID, t.Name, t.Role, t.TokenPrefix, status, t.Scopes)
		}
		return nil
	case "create":
		fs := flag.NewFlagSet("tokens create", flag.ContinueOnError)
		fs.SetOutput(stderr)
		name := fs.String("name", "", "Token name")
		role := fs.String("role", "viewer", "Role: viewer|operator|admin")
		scopesCSV := fs.String("scopes", "", "Optional comma-separated capability scopes")
		expDays := fs.Int("expires-days", 90, "Expiration in days (0 = never)")
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if strings.TrimSpace(*name) == "" {
			return fmt.Errorf("--name is required")
		}
		req := generated.CreateAPITokenRequest{
			Name: strings.TrimSpace(*name),
			Role: generated.UserRole(strings.TrimSpace(*role)),
		}
		if *expDays > 0 {
			req.ExpiresInDays = expDays
		}
		if strings.TrimSpace(*scopesCSV) != "" {
			sc := splitCSV(*scopesCSV)
			req.Scopes = &sc
		}
		res, err := cli.CreateAPIToken(ctx, req)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, res)
		}
		outf(stdout, "Created token #%d (%s, role=%s)\nToken (shown once): %s\n", res.Token.ID, res.Token.Name, res.Token.Role, res.PlainToken)
		return nil
	case "revoke":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail tokens revoke <id>")
		}
		id, err := strconv.Atoi(args[1])
		if err != nil || id <= 0 {
			return fmt.Errorf("invalid token id %q", args[1])
		}
		res, err := cli.RevokeAPIToken(ctx, id)
		if err != nil {
			return err
		}
		return outputAction(stdout, opts.JSONOut, res)
	default:
		return fmt.Errorf("unknown tokens subcommand %q", args[0])
	}
}

func runPasskeys(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("passkeys list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		res, err := cli.ListPasskeys(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, res)
		}
		if len(res.Passkeys) == 0 {
			outln(stdout, "No passkeys registered.")
			return nil
		}
		for _, pk := range res.Passkeys {
			lastUsed := "never"
			if pk.LastUsedAt != nil {
				lastUsed = pk.LastUsedAt.Format("2006-01-02 15:04:05")
			}
			outf(stdout, "#%-3d %-28s user=%-14s synced=%-5v last_used=%s\n",
				pk.ID, pk.Name, pk.Username, pk.BackupState, lastUsed)
		}
		return nil
	case "delete":
		if len(args) < 2 {
			return fmt.Errorf("usage: mergerail passkeys delete <id> [--json]")
		}
		id, err := strconv.Atoi(args[1])
		if err != nil || id <= 0 {
			return fmt.Errorf("invalid passkey id %q", args[1])
		}
		fs := flag.NewFlagSet("passkeys delete", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		res, err := cli.DeletePasskey(ctx, id)
		if err != nil {
			return err
		}
		return outputAction(stdout, *asJSON, res)
	default:
		return fmt.Errorf("unknown passkeys subcommand %q (expected: list|delete)", args[0])
	}
}

func parseRepoArg(arg string) (string, string, error) {
	parts := strings.SplitN(strings.TrimSpace(arg), "/", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", fmt.Errorf("invalid repo %q: expected owner/repo", arg)
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), nil
}

func parseOptionalBool(raw string, dst **bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return err
	}
	*dst = &v
	return nil
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func boolVal(p *bool) bool {
	if p == nil {
		return false
	}
	return *p
}

func intVal(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func strVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func outputAction(w io.Writer, asJSON bool, res generated.ActionResult) error {
	if asJSON {
		return writeJSON(w, res)
	}
	_, err := fmt.Fprintf(w, "ok=%v: %s\n", res.Ok, res.Message)
	return err
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func outf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func outln(w io.Writer, s string) {
	_, _ = fmt.Fprintln(w, s)
}

func printUsage(w io.Writer) {
	outln(w, `mergerail - AI-native CLI and MCP server for MergeRail

Usage:
  mergerail [--url URL] [--token TOKEN] [--json] [--version|-v] <command> [args...]

Commands:
  auth       login | status | logout
  diagnose   Fetch AI-ready diagnostic brief and recommendations
  overview   Show queue overview and runner pool utilization
  analytics  Show merge queue analytics summary and repo breakdown
  queues     list | history | diagnose | reconcile-all | reconcile | pause | resume | abort-batch | retry | promote | eject
  repos      list | available | link | unlink | sync-labels | enable-batch-prereqs
  policy     get | set | repo (list | get | set | delete)
  pools      list | upsert | delete
  events     list audit events
  tokens     list | create | revoke
  passkeys   list | delete
  mcp        Start built-in stdio MCP server (JSON-RPC 2.0)
  update     Update mergerail CLI to the latest verified release (aliases: upgrade, self-update)
  completion Generate shell completion scripts (bash | zsh | fish | powershell)
  version    Show build version
  help       Show help for mergerail commands`)
}
