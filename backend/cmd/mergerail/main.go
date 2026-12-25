// Command mergerail is the AI-native CLI and stdio MCP server for MergeRail.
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
	"strings"
	"syscall"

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

type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return fmt.Sprintf("exit status %d", e.code)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		var exitErr *exitError
		if errors.As(err, &exitErr) {
			if exitErr.msg != "" {
				fmt.Fprintf(os.Stderr, "error: %v\n", exitErr.msg)
			}
			os.Exit(exitErr.code)
		}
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
		return runHelp(ctx, opts, subArgs, stdout)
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
	case "naming":
		return runNaming(ctx, opts, subArgs, stdout, stderr)
	case "pools":
		return runPools(ctx, opts, subArgs, stdout, stderr)
	case "runners":
		return runRunners(ctx, opts, subArgs, stdout, stderr)
	case "events":
		return runEvents(ctx, opts, subArgs, stdout, stderr)
	case "audit":
		return runAudit(ctx, opts, subArgs, stdout, stderr)
	case "users":
		return runUsers(ctx, opts, subArgs, stdout, stderr)
	case "roles":
		return runRoles(ctx, opts, subArgs, stdout, stderr)
	case "permissions":
		return runPermissions(ctx, opts, subArgs, stdout, stderr)
	case "sessions":
		return runSessions(ctx, opts, subArgs, stdout, stderr)
	case "tokens":
		return runTokens(ctx, opts, subArgs, stdout, stderr)
	case "passkeys":
		return runPasskeys(ctx, opts, subArgs, stdout, stderr)
	case "settings":
		return runSettings(ctx, opts, subArgs, stdout, stderr)
	case "system":
		return runSystem(ctx, opts, subArgs, stdout, stderr)
	case "webhooks":
		return runWebhooks(ctx, opts, subArgs, stdout, stderr)
	case "notify":
		return runNotify(ctx, opts, subArgs, stdout, stderr)
	case "server-update":
		return runServerUpdate(ctx, opts, subArgs, stdout, stderr)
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

var commandHelpUsage = map[string]string{ //nolint:gosec // G101: CLI help text strings, not credentials
	"auth":          "Usage: mergerail auth <login|status|logout> [flags]\nRun `mergerail auth login --help` for login options.",
	"queues":        "Usage: mergerail queues <list|history|diagnose|wait|reconcile-all|reconcile|pause|resume|abort-batch|retry|rerun-failed|promote|eject> [args...]",
	"repos":         "Usage: mergerail repos <list|available|link|unlink|sync-labels|enable-batch-prereqs> [args...]",
	"policy":        "Usage: mergerail policy <get|set|simulate|repo> [args...]",
	"naming":        "Usage: mergerail naming <show|preview|set> [flags]",
	"pools":         "Usage: mergerail pools <list|upsert|delete> [args...]",
	"runners":       "Usage: mergerail runners list [--json]",
	"audit":         "Usage: mergerail audit list [--category --action --result --actor --q --cursor --limit --offset] [--json]",
	"users":         "Usage: mergerail users <list|get|create|update|delete> [args...]",
	"roles":         "Usage: mergerail roles <list|get|create|update|delete|set-permissions> [args...]",
	"permissions":   "Usage: mergerail permissions [list] [--json]",
	"sessions":      "Usage: mergerail sessions <list|revoke> [args...]",
	"tokens":        "Usage: mergerail tokens <list|create|rotate|revoke> [args...]",
	"passkeys":      "Usage: mergerail passkeys <list|rename|delete> [args...]",
	"settings":      "Usage: mergerail settings <get|set|probe-forge|backup|backups|notify-test> [args...]",
	"system":        "Usage: mergerail system backups [--verify] [--json]",
	"webhooks":      "Usage: mergerail webhooks <list|get|replay> [args...]",
	"notify":        "Usage: mergerail notify <channels (list|create|update|delete|test)|deliveries> [args...]",
	"server-update": "Usage: mergerail server-update <info|check|apply|status> [args...]",
}

func runHelp(ctx context.Context, opts globalOpts, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		printUsage(stdout)
		return nil
	}
	if msg, ok := commandHelpUsage[args[0]]; ok {
		outln(stdout, msg)
		return nil
	}
	switch args[0] {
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
	case "tokens":
		return runTokens(ctx, opts, args[1:], stdout, stderr)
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
	if len(args) > 0 && args[0] == "bundle" {
		return runDiagnoseBundle(ctx, opts, args[1:], stdout, stderr)
	}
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
	outf(stdout, "Policy v%d: enabled=%v dry_run=%v enrollment=%s batch=%v speculative_depth=%d cancel_queued_pr_ci=%v\n",
		brief.GlobalPolicy.Version, brief.GlobalPolicy.Enabled, brief.GlobalPolicy.DryRun, brief.GlobalPolicy.EnrollmentMode,
		boolVal(brief.GlobalPolicy.BatchEnabled), max(1, intVal(brief.GlobalPolicy.SpeculativeDepth)), boolVal(brief.GlobalPolicy.CancelQueuedPrCi))
	outf(stdout, "Summary: merged_by_queue=%d merged_externally=%d ejected=%d branch_updates=%d cancelled_ci=%d batches_merged=%d trains_promoted=%d ci_runs_saved=%d\n",
		brief.AnalyticsSummary.MergedByQueue, brief.AnalyticsSummary.MergedExternally,
		brief.AnalyticsSummary.EjectedTotal, brief.AnalyticsSummary.BranchUpdates, brief.AnalyticsSummary.CancelledMainCi,
		intVal(brief.AnalyticsSummary.BatchesMerged), intVal(brief.AnalyticsSummary.SpeculativeTrainsPromoted), intVal(brief.AnalyticsSummary.BatchCiRunsSaved))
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
	if len(args) > 0 && args[0] == "flaky-jobs" {
		return runAnalyticsFlakyJobs(ctx, opts, args[1:], stdout, stderr)
	}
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
	outf(stdout, "Analytics (%s): merged_by_queue=%d merged_externally=%d ejected=%d updates=%d cancelled_ci=%d batches_merged=%d/%d trains_promoted=%d prs_in_batches=%d ci_runs_saved=%d\n",
		res.Window, res.Summary.MergedByQueue, res.Summary.MergedExternally, res.Summary.EjectedTotal, res.Summary.BranchUpdates, res.Summary.CancelledMainCi,
		intVal(res.Summary.BatchesMerged), intVal(res.Summary.BatchesCreated), intVal(res.Summary.SpeculativeTrainsPromoted), intVal(res.Summary.PrsMergedInBatches), intVal(res.Summary.BatchCiRunsSaved))
	for _, r := range res.Repos {
		outf(stdout, "  %-30s pool=%-10s mode=%-10s active=%d queued=%d merged=%d ext=%d ejected=%d\n",
			r.RepoFullName, r.PoolName, r.EnrollmentMode, r.ActiveCount, r.QueuedCount, r.MergedByQueue, r.MergedExternally, r.Ejected)
	}
	return nil
}

func parseRepoArg(arg string) (string, string, error) {
	parts := strings.SplitN(strings.TrimSpace(arg), "/", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", fmt.Errorf("invalid repo %q: expected owner/repo", arg)
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), nil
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
  diagnose   Fetch AI-ready diagnostic brief (or 'diagnose bundle' for redacted export)
  overview   Show queue overview and runner pool utilization
  analytics  Show merge queue analytics summary (or 'analytics flaky-jobs' leaderboard)
  queues     list | history | diagnose | wait | reconcile-all | reconcile | pause | resume | abort-batch | retry | rerun-failed | promote | eject
  repos      list | available | link | unlink | sync-labels | enable-batch-prereqs
  policy     get | set | simulate | repo (list | get | set | delete)
  naming     show | preview | set (AI-native reference registry & templates)
  pools          list | upsert | delete
  runners        list (live Forge runner topology and job backlog)
  events         list queue transition events (supports --cursor)
  audit          list security & administrative audit logs (supports --cursor)
  webhooks       list | get | replay inbound Forge webhook deliveries
  users          list | get | create | update | delete
  roles          list | get | create | update | delete | set-permissions
  permissions    list canonical RBAC capability catalog
  sessions       list | revoke
  tokens         list | create | rotate | revoke
  passkeys       list | rename | delete
  settings       get | set | probe-forge | backup | backups | notify-test
  system         backups (list and optionally verify managed SQLite backups)
  notify         channels (list | create | update | delete | test) | deliveries
  server-update  info | check | apply | status
  mcp            Start built-in stdio MCP server (JSON-RPC 2.0)
  update     Update mergerail CLI to the latest verified release (aliases: upgrade, self-update)
  completion Generate shell completion scripts (bash | zsh | fish | powershell)
  version    Show build version
  help       Show help for mergerail commands`)
}
