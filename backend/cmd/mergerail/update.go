package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/GeWuYou/mergerail/internal/cliupdate"
)

// Package-level test seams (left zero-valued in production builds).
var (
	updateAPIBase           string
	updateAllowInsecureHTTP bool
	updateExecutablePath    string
)

func runUpdate(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	checkOnly := fs.Bool("check", false, "Check for updates without downloading or replacing the binary")
	targetVer := fs.String("version", "", "Install or roll back to a specific release tag (e.g. v0.10.0)")
	channel := fs.String("channel", "stable", "Release channel: stable|beta")
	force := fs.Bool("force", false, "Reinstall even when already up to date or running a local dev build")
	repo := fs.String("repo", firstNonEmptyCLI(os.Getenv("MERGERAIL_UPDATE_REPO"), cliupdate.DefaultRepo), "GitHub owner/repo hosting MergeRail releases")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if fs.NArg() > 1 {
		return fmt.Errorf("usage: mergerail update [--check] [--version TAG] [--channel stable|beta] [--force] [--repo owner/repo] [--json] [TAG]")
	}
	resolvedTarget := strings.TrimSpace(*targetVer)
	if fs.NArg() == 1 {
		if resolvedTarget != "" {
			return fmt.Errorf("specify target version either via --version or positional argument, not both")
		}
		resolvedTarget = strings.TrimSpace(fs.Arg(0))
	}

	var statusWriter io.Writer
	if !*asJSON {
		statusWriter = stderr
	}

	res, err := cliupdate.Run(ctx, cliupdate.Options{
		CurrentVersion:    version,
		Repo:              *repo,
		Channel:           *channel,
		TargetVersion:     resolvedTarget,
		Force:             *force,
		CheckOnly:         *checkOnly,
		GitHubAPIBase:     updateAPIBase,
		AllowInsecureHTTP: updateAllowInsecureHTTP,
		ExecutablePath:    updateExecutablePath,
		StatusWriter:      statusWriter,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}

	outln(stdout, res.Message)
	if res.ReleaseURL != "" && (res.Updated || res.UpdateAvailable) {
		outf(stdout, "Release notes: %s\n", res.ReleaseURL)
	}
	return nil
}
