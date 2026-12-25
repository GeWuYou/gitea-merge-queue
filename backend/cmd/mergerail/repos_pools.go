package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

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
		return runReposList(ctx, cli, opts, args[1:], stdout, stderr)
	case "available":
		return runReposAvailable(ctx, cli, opts, args[1:], stdout, stderr)
	case "link":
		return runReposLink(ctx, cli, opts, args[1:], stdout, stderr)
	case "unlink":
		return runReposSimpleAction(ctx, cli, opts, "unlink", args[1:], stdout, stderr)
	case "sync-labels":
		return runReposSyncLabels(ctx, cli, opts, args[1:], stdout, stderr)
	case "enable-batch-prereqs":
		return runReposSimpleAction(ctx, cli, opts, "enable-batch-prereqs", args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown repos subcommand %q", args[0])
	}
}

func runReposList(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("repos list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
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
}

func runReposAvailable(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("repos available", flag.ContinueOnError)
	fs.SetOutput(stderr)
	q := fs.String("query", "", "Substring search filter")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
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
}

func runReposLink(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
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
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail repos link <owner/repo> [flags]")
	}
	owner, repo, err := parseRepoArg(fs.Arg(0))
	if err != nil {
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
}

func runReposSimpleAction(ctx context.Context, cli *railclient.Client, opts globalOpts, action string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("repos "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail repos %s <owner/repo> [--json]", action)
	}
	owner, repo, err := parseRepoArg(fs.Arg(0))
	if err != nil {
		return err
	}
	var res generated.ActionResult
	if action == "unlink" {
		res, err = cli.UnlinkRepo(ctx, owner, repo)
	} else {
		res, err = cli.EnableRepoBatchPrerequisites(ctx, owner, repo)
	}
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}

func runReposSyncLabels(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("repos sync-labels", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail repos sync-labels <owner/repo> [--json]")
	}
	owner, repo, err := parseRepoArg(fs.Arg(0))
	if err != nil {
		return err
	}
	res, err := cli.SyncRepoLabels(ctx, owner, repo)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Labels synced: created=%v existing=%v\n", res.Created, res.Existing)
	return nil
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
		return runPoolsList(ctx, cli, opts, args[1:], stdout, stderr)
	case "upsert":
		return runPoolsUpsert(ctx, cli, opts, args[1:], stdout, stderr)
	case "delete":
		return runPoolsDelete(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown pools subcommand %q", args[0])
	}
}

func runPoolsList(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("pools list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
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
}

func runPoolsUpsert(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("pools upsert", flag.ContinueOnError)
	fs.SetOutput(stderr)
	maxActive := fs.Int("max-active", 1, "Maximum concurrent active pipelines")
	enabled := fs.Bool("enabled", true, "Pool enabled")
	patterns := fs.String("patterns", "*", "Comma-separated repo patterns")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail pools upsert <name> --max-active N [--enabled=true] [--patterns a/b,c/*] [--json]")
	}
	name := fs.Arg(0)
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
}

func runPoolsDelete(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("pools delete", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail pools delete <name> [--json]")
	}
	res, err := cli.DeleteRunnerPool(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}
