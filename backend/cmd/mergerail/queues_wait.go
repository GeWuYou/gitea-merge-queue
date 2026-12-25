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

const (
	exitCodeRejected = 2
	exitCodeTimeout  = 124
)

func runQueuesWait(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("queues wait", flag.ContinueOnError)
	fs.SetOutput(stderr)
	timeout := fs.Duration("timeout", 30*time.Minute, "Maximum time to wait for a terminal state (e.g. 30m, 5m)")
	pollFallback := fs.Duration("poll-fallback", 15*time.Second, "Fallback polling interval when SSE is idle or unavailable")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return err
	}
	if *timeout <= 0 {
		return fmt.Errorf("--timeout must be greater than 0")
	}
	if *pollFallback <= 0 {
		return fmt.Errorf("--poll-fallback must be greater than 0")
	}
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: mergerail queues wait [--timeout 30m] [--poll-fallback 15s] [--json] <owner/repo> <pr>")
	}
	owner, repo, err := parseRepoArg(fs.Arg(0))
	if err != nil {
		return err
	}
	pr, err := strconv.Atoi(fs.Arg(1))
	if err != nil || pr < 1 {
		return fmt.Errorf("pr must be a positive integer")
	}

	cli, err := makeClient(opts)
	if err != nil {
		return err
	}

	result, err := cli.WaitPR(ctx, owner, repo, pr, railclient.WaitPROptions{
		Timeout:      *timeout,
		PollFallback: *pollFallback,
	})
	if err != nil {
		return err
	}

	if *asJSON {
		if err := writeJSON(stdout, result); err != nil {
			return err
		}
	} else {
		printWaitPRResult(stdout, owner+"/"+repo, pr, result)
	}
	return exitErrForWaitResult(result)
}

func exitErrForWaitResult(res railclient.WaitPRResult) error {
	if res.TimedOut {
		return &exitError{code: exitCodeTimeout}
	}
	switch strings.ToUpper(strings.TrimSpace(res.State)) {
	case string(generated.QueueStateMERGED):
		return nil
	case string(generated.QueueStateEJECTED), string(generated.QueueStateREMOVED):
		return &exitError{code: exitCodeRejected}
	default:
		return &exitError{code: exitCodeTimeout}
	}
}

func printWaitPRResult(w io.Writer, repoFullName string, pr int, res railclient.WaitPRResult) {
	if res.TimedOut {
		outf(w, "%s #%d: TIMED OUT after %.2fs (last state: %s)\n", repoFullName, pr, res.WaitedSec, res.State)
		printWaitItemDetails(w, res.Item)
		printWaitDiagnosticsDetails(w, res.Diagnostics)
		return
	}
	outf(w, "%s #%d: %s (waited %.2fs)\n", repoFullName, pr, res.State, res.WaitedSec)
	printWaitItemDetails(w, res.Item)
	printWaitDiagnosticsDetails(w, res.Diagnostics)
}

func printWaitItemDetails(w io.Writer, item *railclient.WaitPRItem) {
	if item == nil {
		return
	}
	if item.Title != "" {
		outf(w, "Title: %s\n", item.Title)
	}
	if item.EjectCategory != nil && *item.EjectCategory != "" {
		outf(w, "Eject category: %s\n", *item.EjectCategory)
	}
	if item.LastError != "" {
		outf(w, "Last error: %s\n", item.LastError)
	}
	if item.LastCISummary != "" {
		outf(w, "CI summary: %s\n", item.LastCISummary)
	}
	if item.LastCIURL != "" {
		outf(w, "CI URL: %s\n", item.LastCIURL)
	}
	if item.MergedByQueue != nil && item.State == string(generated.QueueStateMERGED) {
		outf(w, "Merged by queue: %v\n", *item.MergedByQueue)
	}
}

func printWaitDiagnosticsDetails(w io.Writer, diag *generated.QueueItemDiagnostics) {
	if diag == nil {
		return
	}
	if diag.Reason != "" {
		outf(w, "Reason: %s (next: %s)\n", diag.Reason, diag.NextAction)
	}
	if diag.WaitingForRunner != nil && *diag.WaitingForRunner {
		outf(w, "Waiting for runner: %ds\n", intVal(diag.QueueWaitSec))
	}
	if diag.FailedJobs != nil && len(*diag.FailedJobs) > 0 {
		printFailedJobs(w, *diag.FailedJobs)
	}
}
