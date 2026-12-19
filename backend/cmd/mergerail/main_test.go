package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCLIVersionAndHelpFlags(t *testing.T) {
	origVer, origCommit, origBuilt := version, gitCommit, buildTime
	version, gitCommit, buildTime = "v0.10.0", "abc1234", "2026-12-19T12:00:00Z"
	defer func() {
		version, gitCommit, buildTime = origVer, origCommit, origBuilt
	}()

	for _, args := range [][]string{{"--version"}, {"-v"}, {"version"}} {
		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), args, &stdout, &stderr); err != nil {
			t.Fatalf("run(%v) returned error: %v", args, err)
		}
		if !strings.Contains(stdout.String(), "mergerail v0.10.0") {
			t.Fatalf("run(%v) unexpected stdout: %q", args, stdout.String())
		}
	}

	for _, args := range [][]string{{"version", "--json"}, {"--json", "--version"}, {"--json", "-v"}} {
		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), args, &stdout, &stderr); err != nil {
			t.Fatalf("run(%v) returned error: %v", args, err)
		}
		var payload map[string]string
		if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
			t.Fatalf("run(%v) invalid JSON %q: %v", args, stdout.String(), err)
		}
		if payload["version"] != "v0.10.0" || payload["git_commit"] != "abc1234" {
			t.Fatalf("run(%v) unexpected JSON payload: %+v", args, payload)
		}
	}

	// Subcommand --help must exit cleanly (err == nil) instead of returning flag.ErrHelp.
	for _, args := range [][]string{
		{"auth", "login", "--help"},
		{"update", "--help"},
		{"help", "update"},
		{"help", "auth"},
		{"help", "completion"},
	} {
		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), args, &stdout, &stderr); err != nil {
			t.Fatalf("run(%v) expected nil error on help, got: %v", args, err)
		}
		combined := stdout.String() + stderr.String()
		if strings.TrimSpace(combined) == "" {
			t.Fatalf("run(%v) produced empty help output", args)
		}
	}
}

func TestCLIUpdateAliasesAndCheckJSON(t *testing.T) {
	origVer := version
	origBase := updateAPIBase
	origInsecure := updateAllowInsecureHTTP
	defer func() {
		version = origVer
		updateAPIBase = origBase
		updateAllowInsecureHTTP = origInsecure
	}()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/GeWuYou/mergerail/releases" {
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"tag_name":   "v0.11.0",
					"html_url":   "https://github.com/GeWuYou/mergerail/releases/tag/v0.11.0",
					"prerelease": false,
					"draft":      false,
					"assets":     []any{},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	version = "v0.10.0"
	updateAPIBase = srv.URL
	updateAllowInsecureHTTP = true

	for _, alias := range []string{"update", "upgrade", "self-update"} {
		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), []string{alias, "--check", "--json"}, &stdout, &stderr); err != nil {
			t.Fatalf("run(%s --check --json) failed: %v", alias, err)
		}
		var out map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
			t.Fatalf("run(%s --check --json) invalid JSON: %v\nstdout=%s", alias, err, stdout.String())
		}
		if out["latest_tag"] != "v0.11.0" || out["update_available"] != true || out["action"] != "check_only" {
			t.Fatalf("run(%s --check --json) unexpected result: %+v", alias, out)
		}
	}
}

func TestCLICompletionShells(t *testing.T) {
	shells := []struct {
		shell string
		want  string
	}{
		{"bash", "_mergerail_completions"},
		{"zsh", "#compdef mergerail"},
		{"fish", "complete -c mergerail"},
		{"powershell", "Register-ArgumentCompleter"},
	}
	for _, tc := range shells {
		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), []string{"completion", tc.shell}, &stdout, &stderr); err != nil {
			t.Fatalf("completion %s failed: %v", tc.shell, err)
		}
		if !strings.Contains(stdout.String(), tc.want) {
			t.Fatalf("completion %s output missing %q", tc.shell, tc.want)
		}
	}

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"completion", "tcsh"}, &stdout, &stderr); err == nil {
		t.Fatalf("expected error for unsupported shell")
	}
}
