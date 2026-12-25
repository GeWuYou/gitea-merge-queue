package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func runQueues(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	if args[0] == "wait" {
		return runQueuesWait(ctx, opts, args[1:], stdout, stderr)
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		return runQueuesList(ctx, cli, opts, args[1:], stdout, stderr)
	case "diagnose":
		return runQueuesDiagnose(ctx, cli, opts, args[1:], stdout, stderr)
	case "history":
		return runQueuesHistory(ctx, cli, opts, args[1:], stdout, stderr)
	case "reconcile-all":
		return runQueuesReconcileAll(ctx, cli, opts, args[1:], stdout, stderr)
	case "reconcile", "pause", "resume", "abort-batch":
		return runQueuesRepoAction(ctx, cli, opts, args[0], args[1:], stdout, stderr)
	case "retry", "rerun-failed", "promote", "eject":
		return runQueuesPRAction(ctx, cli, opts, args[0], args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown queues subcommand %q", args[0])
	}
}

func runQueuesList(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("queues list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repoFilter := fs.String("repo", "", "Optional owner/repo to inspect a single repository queue")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if strings.TrimSpace(*repoFilter) != "" {
		owner, repo, pErr := parseRepoArg(*repoFilter)
		if pErr != nil {
			return pErr
		}
		q, qErr := cli.GetRepoQueue(ctx, owner, repo)
		if qErr != nil {
			return qErr
		}
		if *asJSON {
			return writeJSON(stdout, q)
		}
		printRepoQueue(stdout, q)
		return nil
	}
	res, err := cli.ListQueues(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	for _, q := range res.Queues {
		printRepoQueue(stdout, q)
	}
	return nil
}

func printRepoQueue(w io.Writer, q generated.RepoQueueView) {
	outf(w, "%s (pool=%s, mode=%s, paused=%v, batch=%v): %d item(s)\n",
		q.RepoFullName, q.PoolName, q.EnrollmentMode, q.Paused, boolVal(q.BatchEnabled), len(q.Items))
	if q.ActiveHead != nil {
		outf(w, "  active_head: #%-4d %-14s %-20s%s %s\n",
			q.ActiveHead.PrNumber, q.ActiveHead.State, strVal(q.ActiveHead.Author), laneBadge(q.ActiveHead.Lane), q.ActiveHead.Title)
	}
	if q.ActiveBatch != nil {
		printActiveBatchSummary(w, *q.ActiveBatch)
	}
	if q.ActiveBatches != nil && len(*q.ActiveBatches) > 1 {
		for _, batch := range (*q.ActiveBatches)[1:] {
			printActiveBatchSummary(w, batch)
		}
	}
	for _, it := range q.Items {
		outf(w, "  #%-4d %-14s %-20s%s %s\n", it.PrNumber, it.State, strVal(it.Author), laneBadge(it.Lane), it.Title)
	}
}

func printActiveBatchSummary(w io.Writer, b generated.ActiveBatchView) {
	lane := laneBadge(b.Lane)
	train := ""
	if b.TrainPosition != nil {
		train = fmt.Sprintf(" train=%d", *b.TrainPosition)
	}
	pr := ""
	if b.BatchPrNumber > 0 {
		pr = fmt.Sprintf(" batch_pr=#%d", b.BatchPrNumber)
	}
	outf(w, "  active_batch: %s state=%s%s%s%s members=%v\n",
		b.ID, b.State, lane, train, pr, b.MemberPrs)
}

func laneBadge(lane *string) string {
	if lane == nil || strings.TrimSpace(*lane) == "" {
		return ""
	}
	return fmt.Sprintf(" [lane:%s]", strings.TrimSpace(*lane))
}

func runQueuesDiagnose(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("queues diagnose", flag.ContinueOnError)
	fs.SetOutput(stderr)
	attempt := fs.String("attempt-id", "", "Inspect the exact queue attempt UUIDv7 from history")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() != 2 {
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
	result, err := cli.QueueItemDiagnostics(ctx, owner, repo, pr, strings.TrimSpace(*attempt))
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, result)
	}
	printQueueItemDiagnostics(stdout, result)
	return nil
}

func runQueuesHistory(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("queues history", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "Filter owner/repo")
	state := fs.String("state", "", "Filter MERGED|EJECTED|REMOVED")
	limit := fs.Int("limit", 25, "Limit")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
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
}

func runQueuesReconcileAll(ctx context.Context, cli *railclient.Client, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("queues reconcile-all", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	res, err := cli.ReconcileAll(ctx)
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}

func runQueuesRepoAction(ctx context.Context, cli *railclient.Client, opts globalOpts, action string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("queues "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mergerail queues %s <owner/repo> [--json]", action)
	}
	owner, repo, err := parseRepoArg(fs.Arg(0))
	if err != nil {
		return err
	}
	var res generated.ActionResult
	switch action {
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
	return outputAction(stdout, *asJSON, res)
}

func runQueuesPRAction(ctx context.Context, cli *railclient.Client, opts globalOpts, action string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("queues "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	reason := fs.String("reason", "", "Ejection reason")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mergerail queues %s <owner/repo> <pr> [--reason ...] [--json]", action)
	}
	owner, repo, err := parseRepoArg(fs.Arg(0))
	if err != nil {
		return err
	}
	pr, err := strconv.Atoi(fs.Arg(1))
	if err != nil || pr <= 0 {
		return fmt.Errorf("invalid PR number %q", fs.Arg(1))
	}
	var res generated.ActionResult
	switch action {
	case "retry":
		res, err = cli.RetryPR(ctx, owner, repo, pr)
	case "rerun-failed":
		res, err = cli.RerunFailedPR(ctx, owner, repo, pr)
	case "promote":
		res, err = cli.PromotePR(ctx, owner, repo, pr)
	case "eject":
		res, err = cli.EjectPR(ctx, owner, repo, pr, *reason)
	}
	if err != nil {
		return err
	}
	return outputAction(stdout, *asJSON, res)
}

func printQueueItemDiagnostics(w io.Writer, result generated.QueueItemDiagnostics) {
	outf(w, "%s #%d (attempt %s): %s / %s\n", result.RepoFullName, result.PrNumber, result.AttemptID, result.State, result.Reason)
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
	if result.WaitingForRunner != nil && *result.WaitingForRunner {
		outf(w, "Waiting for runner: %ds\n", intVal(result.QueueWaitSec))
	}
	if result.FailedJobs != nil && len(*result.FailedJobs) > 0 {
		printFailedJobs(w, *result.FailedJobs)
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

func printFailedJobs(w io.Writer, jobs []generated.FailedJobSummary) {
	outf(w, "Failed jobs (%d):\n", len(jobs))
	for _, job := range jobs {
		outf(w, "  - %s (%s)", job.Name, job.Conclusion)
		if job.URL != nil && *job.URL != "" {
			outf(w, " %s", *job.URL)
		}
		outln(w, "")
		if job.LogTail != nil && strings.TrimSpace(*job.LogTail) != "" {
			for _, line := range strings.Split(*job.LogTail, "\n") {
				outf(w, "      %s\n", line)
			}
		}
	}
}
