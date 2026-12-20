package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/railclient"
)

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
		outf(stdout, "  batch_enabled=%v batch_max_size=%d batch_min_wait_sec=%d speculative_depth=%d\n",
			boolVal(gp.BatchEnabled), intVal(gp.BatchMaxSize), intVal(gp.BatchMinWaitSec), max(1, intVal(gp.SpeculativeDepth)))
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
		mergeMethod := fs.String("merge-method", "", "auto|merge|squash|rebase|rebase-merge|fast-forward-only")
		updateStyle := fs.String("update-style", "", "merge|rebase")
		cancelMain := fs.String("cancel-superseded-main-ci", "", "true|false")
		cancelQueued := fs.String("cancel-queued-pr-ci", "", "true|false")
		batchEnabled := fs.String("batch-enabled", "", "true|false")
		batchMax := fs.Int("batch-max-size", 0, "2..10")
		batchWait := fs.Int("batch-min-wait", -1, "0..300")
		batchFallback := fs.String("batch-fallback", "", "bisect|serial")
		batchStyle := fs.String("batch-commit-style", "", "merge|squash")
		specDepth := fs.Int("speculative-depth", 0, "1..4 (speculative train depth)")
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
		if *specDepth > 0 {
			patch.SpeculativeDepth = specDepth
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
		outf(stdout, "Saved global policy v%d (enabled=%v, dry_run=%v, batch=%v, speculative_depth=%d, cancel_queued_pr_ci=%v)\n",
			saved.Version, saved.Enabled, saved.DryRun, boolVal(saved.BatchEnabled), max(1, intVal(saved.SpeculativeDepth)), boolVal(saved.CancelQueuedPrCi))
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
			outf(stdout, "%-30s paused=%-5v mode=%-10s merge=%-17s del_branch=%-12s ci_timeout=%dm batch=%v(max=%d,depth=%d)\n",
				ov.RepoFullName, ov.Paused, strVal(ov.EnrollmentMode), strVal(ov.MergeMethod),
				strVal(ov.DeleteBranchAfterMerge), intVal(ov.CiTimeoutMin), boolVal(ov.BatchEnabled), intVal(ov.BatchMaxSize), intVal(ov.SpeculativeDepth))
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
				outf(stdout, "  ci_timeout_min=%d cancel_main_ci=%v cancel_queued_pr_ci=%v batch=%v max=%d min_wait=%d fallback=%s style=%s speculative_depth=%d\n",
					intVal(ov.CiTimeoutMin), boolVal(ov.CancelSupersededMainCi), boolVal(ov.CancelQueuedPrCi),
					boolVal(ov.BatchEnabled), intVal(ov.BatchMaxSize), intVal(ov.BatchMinWaitSec),
					strVal(ov.BatchFallbackStrategy), strVal(ov.BatchCommitStyle), intVal(ov.SpeculativeDepth))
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
		specDepth := fs.Int("speculative-depth", 0, "1..4 (speculative train depth)")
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
		if *specDepth > 0 {
			patch.SpeculativeDepth = specDepth
		}
		saved, err := cli.PatchRepoOverride(ctx, owner, repo, patch)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(stdout, saved)
		}
		outf(stdout, "Saved repo override for %s (mode=%s, merge=%s, delete_branch=%s, ci_timeout=%dm, batch=%v, speculative_depth=%d)\n",
			saved.RepoFullName, strVal(saved.EnrollmentMode), strVal(saved.MergeMethod),
			strVal(saved.DeleteBranchAfterMerge), intVal(saved.CiTimeoutMin), boolVal(saved.BatchEnabled), intVal(saved.SpeculativeDepth))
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
