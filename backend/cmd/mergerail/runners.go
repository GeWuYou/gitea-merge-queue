package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

func runRunners(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "list":
		return runRunnersList(ctx, opts, args[1:], stdout, stderr)
	case "-h", "--help", "help":
		outln(stdout, "Usage: mergerail runners list [--json]")
		return nil
	default:
		return fmt.Errorf("unknown runners subcommand %q (expected: list)", args[0])
	}
}

func runRunnersList(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("runners list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	res, err := cli.ListRunners(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	printRunnersTopology(stdout, res)
	return nil
}

func printRunnersTopology(stdout io.Writer, res generated.RunnerTopologyResponse) {
	outf(stdout, "Runner Topology (scope=%s observed_at=%s):\n", res.ProbeScope, res.ObservedAt.Format("2006-01-02T15:04:05Z"))
	outf(stdout, "  runners: online=%d offline=%d stale=%d | jobs: waiting=%d running=%d max_wait=%ds\n",
		res.OnlineCount, res.OfflineCount, res.StaleCount, res.WaitingJobsTotal, res.RunningJobsTotal, res.MaxWaitSec)
	printRunnerRows(stdout, res.Runners)
	printRunnerBacklogs(stdout, res.LabelBacklogs, res.RepoBacklogs)
}

func printRunnerRows(stdout io.Writer, runners []generated.ForgeRunnerView) {
	if len(runners) == 0 {
		outln(stdout, "  No runners reported.")
		return
	}
	for _, r := range runners {
		obs := ""
		if r.ObservedOnly {
			obs = " (observed)"
		}
		outf(stdout, "  - %-24s id=%-4d state=%-7s scope=%-8s labels=%s%s\n",
			r.Name, r.ID, formatRunnerState(r), r.Scope, strings.Join(r.Labels, ","), obs)
	}
}

func formatRunnerState(r generated.ForgeRunnerView) string {
	switch {
	case r.Online && r.Busy:
		return "busy"
	case r.Online:
		return "online"
	case r.ObservedOnly || strings.EqualFold(r.Status, "unverified"):
		return "unverified"
	case r.Stale:
		return "stale"
	default:
		return "offline"
	}
}

func printRunnerBacklogs(stdout io.Writer, labels []generated.RunnerLabelBacklog, repos []generated.RunnerRepoBacklog) {
	if len(labels) > 0 {
		outln(stdout, "Label Backlogs:")
		for _, lb := range labels {
			outf(stdout, "  - %-20s online=%d busy=%d waiting=%d running=%d max_wait=%ds\n",
				lb.Label, lb.OnlineRunners, lb.BusyRunners, lb.WaitingJobs, lb.RunningJobs, lb.MaxWaitSec)
		}
	}
	if len(repos) > 0 {
		outln(stdout, "Repo Backlogs:")
		for _, rb := range repos {
			outf(stdout, "  - %-30s waiting=%d running=%d max_wait=%ds\n",
				rb.RepoFullName, rb.WaitingJobs, rb.RunningJobs, rb.MaxWaitSec)
		}
	}
}
