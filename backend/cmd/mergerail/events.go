package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/GeWuYou/mergerail/internal/railclient"
)

func runEvents(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 && args[0] == "list" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("events", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "Filter owner/repo")
	pr := fs.Int("pr", 0, "Filter PR number")
	kind := fs.String("kind", "", "Filter event kind")
	cursor := fs.String("cursor", "", "Opaque keyset pagination cursor from next_cursor")
	limit := fs.Int("limit", 30, "Limit")
	offset := fs.Int("offset", 0, "Offset (mutually exclusive with --cursor)")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	res, err := cli.ListEvents(ctx, *repo, *kind, *pr, *limit, *offset, *cursor)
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
	if res.NextCursor != nil && *res.NextCursor != "" {
		outf(stdout, "Next cursor: %s\n", *res.NextCursor)
	}
	return nil
}

func runAudit(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "list":
		return runAuditList(ctx, opts, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown audit subcommand %q (expected: list)", args[0])
	}
}

func runAuditList(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("audit list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	category := fs.String("category", "", "Filter category: auth|access|policy|repo|system")
	action := fs.String("action", "", "Filter action name")
	result := fs.String("result", "", "Filter result: success|denied|failed")
	actor := fs.String("actor", "", "Filter actor name")
	q := fs.String("q", "", "Substring search across summary/target/metadata")
	since := fs.String("since", "", "Filter entries since RFC3339 timestamp")
	until := fs.String("until", "", "Filter entries until RFC3339 timestamp")
	cursor := fs.String("cursor", "", "Opaque keyset pagination cursor from next_cursor")
	limit := fs.Int("limit", 50, "Limit (1..200)")
	offset := fs.Int("offset", 0, "Offset (mutually exclusive with --cursor)")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	res, err := cli.ListSecurityAuditLogs(ctx, railclient.SecurityAuditQuery{
		Category: strings.TrimSpace(*category),
		Action:   strings.TrimSpace(*action),
		Result:   strings.TrimSpace(*result),
		Actor:    strings.TrimSpace(*actor),
		Query:    strings.TrimSpace(*q),
		Since:    strings.TrimSpace(*since),
		Until:    strings.TrimSpace(*until),
		Cursor:   strings.TrimSpace(*cursor),
		Limit:    *limit,
		Offset:   *offset,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	outf(stdout, "Security Audit Logs (%d / %d):\n", len(res.Items), res.Total)
	for _, it := range res.Items {
		actorName := strVal(it.ActorName)
		if actorName == "" {
			actorName = string(it.ActorType)
		}
		outf(stdout, "  %s  %-7s %-7s %-24s %-14s %s\n",
			it.CreatedAt.Format("2006-01-02 15:04:05"), it.Category, it.Result, it.Action, actorName, it.Summary)
	}
	if res.NextCursor != nil && *res.NextCursor != "" {
		outf(stdout, "Next cursor: %s\n", *res.NextCursor)
	}
	return nil
}
