package gitops

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/forge"
)

func TestWithForgeCapabilitiesAuthAndRefs(t *testing.T) {
	// Default (Gitea/GitHub): refs/pull/%d/head + x-access-token.
	giteaBuilder := NewExecBuilder(t.TempDir(), "https://gitea.example.com/api/v1", "tok-gitea")
	if got := giteaBuilder.prRef(42); got != "refs/pull/42/head" {
		t.Fatalf("expected default refs/pull/42/head, got %q", got)
	}
	wantGiteaAuth := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:tok-gitea"))
	if got := giteaBuilder.gitBasicAuthHeader(); got != wantGiteaAuth {
		t.Fatalf("unexpected gitea auth header: %q", got)
	}
	if got := giteaBuilder.remoteURL("acme", "app"); got != "https://gitea.example.com/acme/app.git" {
		t.Fatalf("unexpected gitea remote URL: %q", got)
	}

	// GitHub cloud API URL rewrites to github.com for git operations.
	ghBuilder := NewExecBuilder(t.TempDir(), "https://api.github.com", "tok-gh").
		WithForgeCapabilities(forge.DefaultCapabilities(forge.TypeGitHub))
	if got := ghBuilder.prRef(7); got != "refs/pull/7/head" {
		t.Fatalf("expected github refs/pull/7/head, got %q", got)
	}
	if got := ghBuilder.remoteURL("acme", "app"); got != "https://github.com/acme/app.git" {
		t.Fatalf("expected github.com remote URL, got %q", got)
	}
	wantGHAuth := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:tok-gh"))
	if got := ghBuilder.gitBasicAuthHeader(); got != wantGHAuth {
		t.Fatalf("unexpected github auth header: %q", got)
	}

	// GitLab: refs/merge-requests/%d/head + oauth2.
	glBuilder := NewExecBuilder(t.TempDir(), "https://gitlab.example.com/api/v4", "tok-gl").
		WithForgeCapabilities(forge.DefaultCapabilities(forge.TypeGitLab))
	if got := glBuilder.prRef(19); got != "refs/merge-requests/19/head" {
		t.Fatalf("expected gitlab refs/merge-requests/19/head, got %q", got)
	}
	if got := glBuilder.remoteURL("acme", "app"); got != "https://gitlab.example.com/acme/app.git" {
		t.Fatalf("unexpected gitlab remote URL: %q", got)
	}
	wantGLAuth := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("oauth2:tok-gl"))
	if got := glBuilder.gitBasicAuthHeader(); got != wantGLAuth {
		t.Fatalf("unexpected gitlab auth header: %q", got)
	}
}

func TestExecBuilder_GitLabMergeRequestRefs(t *testing.T) {
	root := t.TempDir()
	bareDir := filepath.Join(root, "remote.git")
	workDir := filepath.Join(root, "work")
	if err := os.MkdirAll(bareDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o750); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, bareDir, "init", "--bare", "--initial-branch=main")
	runGitTest(t, workDir, "init", "--initial-branch=main")
	runGitTest(t, workDir, "remote", "add", "origin", bareDir)

	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, workDir, "add", ".")
	runGitTest(t, workDir, "commit", "-m", "initial")
	baseSHA := runGitTest(t, workDir, "rev-parse", "HEAD")
	runGitTest(t, workDir, "push", "origin", "main")

	// MR !10 pushed exclusively under refs/merge-requests/10/head.
	runGitTest(t, workDir, "checkout", "-b", "mr-10", "main")
	if err := os.WriteFile(filepath.Join(workDir, "mr10.txt"), []byte("mr10\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, workDir, "add", ".")
	runGitTest(t, workDir, "commit", "-m", "feat: mr10")
	mr10SHA := runGitTest(t, workDir, "rev-parse", "HEAD")
	runGitTest(t, workDir, "push", "origin", "HEAD:refs/merge-requests/10/head")

	// MR !11 pushed exclusively under refs/merge-requests/11/head.
	runGitTest(t, workDir, "checkout", "-b", "mr-11", "main")
	if err := os.WriteFile(filepath.Join(workDir, "mr11.txt"), []byte("mr11\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, workDir, "add", ".")
	runGitTest(t, workDir, "commit", "-m", "feat: mr11")
	mr11SHA := runGitTest(t, workDir, "rev-parse", "HEAD")
	runGitTest(t, workDir, "push", "origin", "HEAD:refs/merge-requests/11/head")

	builder := NewLocalExecBuilder(filepath.Join(root, "cache"), func(_, _ string) string { return bareDir }).
		WithForgeCapabilities(forge.DefaultCapabilities(forge.TypeGitLab))

	res, err := builder.BuildBatchBranch(context.Background(), BuildBatchRequest{
		Owner:       "acme",
		Repo:        "service",
		BaseBranch:  "main",
		BaseSHA:     baseSHA,
		BatchBranch: "mq-batch-gl-1",
		CommitStyle: "merge",
		Items: []BatchPRInput{
			{PRNumber: 10, HeadBranch: "mr-10", HeadSHA: mr10SHA, Title: "MR 10"},
			{PRNumber: 11, HeadBranch: "mr-11", HeadSHA: mr11SHA, Title: "MR 11"},
		},
	})
	if err != nil {
		t.Fatalf("BuildBatchBranch with GitLab MR refs failed: %v", err)
	}
	if len(res.Included) != 2 || res.BatchHeadSHA == "" {
		t.Fatalf("expected 2 included MRs, got %+v", res)
	}
	tree := runGitTest(t, bareDir, "ls-tree", "--name-only", res.BatchHeadSHA)
	if !strings.Contains(tree, "mr10.txt") || !strings.Contains(tree, "mr11.txt") {
		t.Fatalf("expected mr10.txt and mr11.txt in batch tree, got:\n%s", tree)
	}
}
