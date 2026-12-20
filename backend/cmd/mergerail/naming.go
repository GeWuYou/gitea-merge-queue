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

func runNaming(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"show"}
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "show":
		return runNamingShow(ctx, cli, opts, args[1:], stdout, stderr)
	case "preview":
		return runNamingPreview(ctx, cli, opts, args[1:], stdout, stderr)
	case "set":
		return runNamingSet(ctx, cli, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown naming subcommand %q (expected: show|preview|set)", args[0])
	}
}

func runNamingShow(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("naming show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "Optional repository full name (owner/repo) for 4-layer resolution")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cat, err := cli.GetNamingCatalog(ctx, *repo)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, cat)
	}
	header := "Global Naming Templates"
	if cat.Repo != nil && *cat.Repo != "" {
		header = fmt.Sprintf("Effective Naming Templates (%s)", *cat.Repo)
	}
	outf(stdout, "%s:\n", header)
	for _, slot := range cat.Effective {
		tpl := slot.Template
		if tpl == "" {
			tpl = "(empty)"
		}
		outf(stdout, "  %-20s [%-8s] %s\n", slot.Slot, slot.Source, tpl)
	}
	outln(stdout, "\nReference Prefix Registry:")
	for _, r := range cat.Refs {
		outf(stdout, "  %-4s %-15s [%-8s] %s (%s)\n", r.Prefix+"-", r.Entity, r.Status, r.Example, r.Description)
	}
	outln(stdout, "\nBuilt-In Presets:")
	for _, p := range cat.Presets {
		outf(stdout, "  %-20s %s\n", p.ID, p.Name)
	}
	return nil
}

func runNamingPreview(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("naming preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	slot := fs.String("slot", "", "Naming slot (candidate_pr_title|merge_commit_title|merge_commit_body|squash_commit_title|squash_commit_body)")
	tpl := fs.String("template", "", "Template string to validate and preview")
	repo := fs.String("repo", "", "Optional owner/repo to sample a real candidate")
	candRef := fs.String("candidate-ref", "", "Optional candidate reference (e.g. B-11)")
	kind := fs.String("kind", "", "Optional sample candidate kind (batch|train|single)")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*slot) == "" {
		return fmt.Errorf("usage: mergerail naming preview --slot <slot> --template <tpl> [--repo owner/repo] [--json]")
	}
	req := generated.NamingPreviewRequest{
		Slot:     generated.NamingSlot(strings.TrimSpace(*slot)),
		Template: *tpl,
	}
	if r := strings.TrimSpace(*repo); r != "" {
		req.Repo = &r
	}
	if ref := strings.TrimSpace(*candRef); ref != "" {
		req.CandidateRef = &ref
	}
	if k := strings.TrimSpace(*kind); k != "" {
		ck := generated.CandidateKind(k)
		req.CandidateKind = &ck
	}
	res, err := cli.PreviewNaming(ctx, req)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	if !res.Valid {
		outf(stdout, "INVALID (%s):\n", res.Slot)
		for _, e := range res.Errors {
			hint := ""
			if e.Hint != nil && *e.Hint != "" {
				hint = " — " + *e.Hint
			}
			outf(stdout, "  [%s] offset=%d: %s%s\n", e.Code, e.Offset, e.Message, hint)
		}
		return fmt.Errorf("template validation failed (%d error(s))", len(res.Errors))
	}
	outf(stdout, "Valid (%s, source=%s, truncated=%v):\n%s\n", res.Slot, res.SampleSource, res.Truncated, res.Rendered)
	return nil
}

func runNamingSet(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	req, asJSON, err := parseNamingSetRequest(opts, args, stderr)
	if err != nil {
		return err
	}
	res, err := cli.UpdateNaming(ctx, req)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSON(stdout, res)
	}
	printNamingUpdateResult(stdout, res)
	return nil
}

func parseNamingSetRequest(opts globalOpts, args []string, stderr io.Writer) (generated.UpdateNamingRequest, bool, error) {
	fs := flag.NewFlagSet("naming set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scope := fs.String("scope", "global", "global|repo")
	repo := fs.String("repo", "", "Repository full name (owner/repo), required when --scope=repo")
	candTitle := fs.String("candidate-pr-title", "", "Candidate PR title template")
	mergeTitle := fs.String("merge-commit-title", "", "Merge commit subject template")
	mergeBody := fs.String("merge-commit-body", "", "Merge commit body template (pass \"\" to disable trailers)")
	squashTitle := fs.String("squash-commit-title", "", "Squash commit subject template")
	squashBody := fs.String("squash-commit-body", "", "Squash commit body template (pass \"\" to disable trailers)")
	resetCSV := fs.String("reset", "", "Comma-separated slot names to reset to inherit/default")
	dryRun := fs.Bool("dry-run", false, "Validate and preview diff without saving")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return generated.UpdateNamingRequest{}, false, err
	}

	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	req := generated.UpdateNamingRequest{
		Scope: generated.UpdateNamingRequestScope(strings.TrimSpace(*scope)),
	}
	if *dryRun {
		v := true
		req.DryRun = &v
	}
	if r := strings.TrimSpace(*repo); r != "" {
		req.Repo = &r
	}
	req.Templates = collectNamingTemplates(visited, *candTitle, *mergeTitle, *mergeBody, *squashTitle, *squashBody)
	if rawResets := splitCSV(*resetCSV); len(rawResets) > 0 {
		resets := make([]generated.NamingSlot, 0, len(rawResets))
		for _, r := range rawResets {
			resets = append(resets, generated.NamingSlot(r))
		}
		req.ResetSlots = &resets
	}
	return req, *asJSON, nil
}

func collectNamingTemplates(
	visited map[string]bool,
	candTitle, mergeTitle, mergeBody, squashTitle, squashBody string,
) *generated.NamingTemplates {
	tpls := &generated.NamingTemplates{}
	hasTemplates := false
	setIfVisited := func(flagName string, val string, dst **string) {
		if visited[flagName] {
			v := val
			*dst = &v
			hasTemplates = true
		}
	}
	setIfVisited("candidate-pr-title", candTitle, &tpls.CandidatePrTitle)
	setIfVisited("merge-commit-title", mergeTitle, &tpls.MergeCommitTitle)
	setIfVisited("merge-commit-body", mergeBody, &tpls.MergeCommitBody)
	setIfVisited("squash-commit-title", squashTitle, &tpls.SquashCommitTitle)
	setIfVisited("squash-commit-body", squashBody, &tpls.SquashCommitBody)
	if !hasTemplates {
		return nil
	}
	return tpls
}

func printNamingUpdateResult(stdout io.Writer, res generated.UpdateNamingResponse) {
	status := "Applied"
	if !res.Applied {
		status = "Dry-run"
	}
	target := string(res.Scope)
	if res.Repo != nil && *res.Repo != "" {
		target += " (" + *res.Repo + ")"
	}
	outf(stdout, "%s naming update for %s (%d change(s)):\n", status, target, len(res.Changes))
	for _, ch := range res.Changes {
		outf(stdout, "  %-20s -> [%s] %s\n", ch.Slot, ch.SourceAfter, ch.Preview)
	}
}
