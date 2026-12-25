package gitops

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=Tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func setupLocalBareFixture(t *testing.T) (bareDir string, baseSHA string, prSHAs map[int]string) {
	t.Helper()
	root := t.TempDir()
	bareDir = filepath.Join(root, "remote.git")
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

	if err := os.WriteFile(filepath.Join(workDir, "shared.txt"), []byte("line-1\nbase-content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, workDir, "add", ".")
	runGitTest(t, workDir, "commit", "-m", "initial commit")
	baseSHA = runGitTest(t, workDir, "rev-parse", "HEAD")
	runGitTest(t, workDir, "push", "origin", "main")

	prSHAs = make(map[int]string)

	// PR #1: touches shared.txt + adds a.txt (clean against base)
	runGitTest(t, workDir, "checkout", "-b", "feat-1", "main")
	if err := os.WriteFile(filepath.Join(workDir, "shared.txt"), []byte("line-1\nfrom-pr-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "a.txt"), []byte("hello from pr1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, workDir, "add", ".")
	runGitTest(t, workDir, "commit", "-m", "feat: pr1")
	prSHAs[1] = runGitTest(t, workDir, "rev-parse", "HEAD")
	runGitTest(t, workDir, "push", "origin", "HEAD:refs/pull/1/head", "HEAD:refs/heads/feat-1")

	// PR #2: modifies shared.txt differently -> conflicts with PR #1!
	runGitTest(t, workDir, "checkout", "-b", "feat-2", "main")
	if err := os.WriteFile(filepath.Join(workDir, "shared.txt"), []byte("line-1\nfrom-pr-2-conflict\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, workDir, "add", ".")
	runGitTest(t, workDir, "commit", "-m", "feat: pr2 conflict")
	prSHAs[2] = runGitTest(t, workDir, "rev-parse", "HEAD")
	runGitTest(t, workDir, "push", "origin", "HEAD:refs/pull/2/head", "HEAD:refs/heads/feat-2")

	// PR #3: adds c.txt -> clean against both main and PR #1!
	runGitTest(t, workDir, "checkout", "-b", "feat-3", "main")
	if err := os.WriteFile(filepath.Join(workDir, "c.txt"), []byte("hello from pr3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, workDir, "add", ".")
	runGitTest(t, workDir, "commit", "-m", "feat: pr3")
	prSHAs[3] = runGitTest(t, workDir, "rev-parse", "HEAD")
	runGitTest(t, workDir, "push", "origin", "HEAD:refs/pull/3/head", "HEAD:refs/heads/feat-3")

	return bareDir, baseSHA, prSHAs
}

func TestExecBuilder_ConflictSingleEjectionPreservesHealthyPRs(t *testing.T) {
	bareDir, baseSHA, prSHAs := setupLocalBareFixture(t)
	cacheDir := filepath.Join(t.TempDir(), "git-cache")
	builder := NewLocalExecBuilder(cacheDir, func(_, _ string) string { return bareDir })

	res, err := builder.BuildBatchBranch(context.Background(), BuildBatchRequest{
		Owner:       "gewuyou",
		Repo:        "CoreGrid",
		BaseBranch:  "main",
		BaseSHA:     baseSHA,
		BatchBranch: "mq-batch-1",
		CommitStyle: "merge",
		Items: []BatchPRInput{
			{PRNumber: 1, HeadBranch: "feat-1", HeadSHA: prSHAs[1], Title: "PR 1"},
			{PRNumber: 2, HeadBranch: "feat-2", HeadSHA: prSHAs[2], Title: "PR 2 Conflict"},
			{PRNumber: 3, HeadBranch: "feat-3", HeadSHA: prSHAs[3], Title: "PR 3"},
		},
	})
	if err != nil {
		t.Fatalf("BuildBatchBranch failed: %v", err)
	}
	if len(res.Included) != 2 || res.Included[0].PRNumber != 1 || res.Included[1].PRNumber != 3 {
		t.Fatalf("expected PR #1 and #3 included, got %+v", res.Included)
	}
	if len(res.Conflicted) != 0 {
		t.Fatalf("expected zero base conflicts (PR #2 conflicts with PR #1 only), got %+v", res.Conflicted)
	}
	if len(res.Deferred) != 1 || res.Deferred[0].PRNumber != 2 {
		t.Fatalf("expected ONLY PR #2 deferred, got %+v", res.Deferred)
	}
	if res.BatchHeadSHA == "" {
		t.Fatal("expected non-empty BatchHeadSHA")
	}

	// Verify mq-batch-1 was pushed to the bare remote and contains both a.txt and c.txt.
	pushedSHA := runGitTest(t, bareDir, "rev-parse", "refs/heads/mq-batch-1")
	if pushedSHA != res.BatchHeadSHA {
		t.Fatalf("expected bare mq-batch-1 SHA %s, got %s", res.BatchHeadSHA, pushedSHA)
	}
	treeFiles := runGitTest(t, bareDir, "ls-tree", "--name-only", pushedSHA)
	if !strings.Contains(treeFiles, "a.txt") || !strings.Contains(treeFiles, "c.txt") {
		t.Fatalf("expected pushed batch tree to contain a.txt and c.txt, got:\n%s", treeFiles)
	}
}

func TestExecBuilder_DoesNotPushWhenCandidateIdentityCannotBeRecorded(t *testing.T) {
	bareDir, baseSHA, prSHAs := setupLocalBareFixture(t)
	builder := NewLocalExecBuilder(t.TempDir(), func(_, _ string) string { return bareDir })
	const branch = "mq-batch-1"
	writeErr := errors.New("could not persist candidate")
	_, err := builder.BuildBatchBranch(context.Background(), BuildBatchRequest{
		Owner: "acme", Repo: "app", BaseBranch: "main", BaseSHA: baseSHA, BatchBranch: branch,
		Items: []BatchPRInput{
			{PRNumber: 1, HeadBranch: "feat-1", HeadSHA: prSHAs[1]},
			{PRNumber: 3, HeadBranch: "feat-3", HeadSHA: prSHAs[3]},
		},
		BeforePush: func(result BuildBatchResult) error {
			if result.BatchHeadSHA == "" || len(result.Included) != 2 {
				t.Fatalf("candidate identity is incomplete before push: %+v", result)
			}
			return writeErr
		},
	})
	if !errors.Is(err, writeErr) {
		t.Fatalf("expected recording error, got %v", err)
	}
	if ref := runGitTest(t, bareDir, "for-each-ref", "--format=%(refname)", "refs/heads/"+branch); ref != "" {
		t.Fatalf("candidate was pushed without a recorded identity: %s", ref)
	}
}

func TestExecBuilder_SquashStyleBuildsLinearCommits(t *testing.T) {
	bareDir, baseSHA, prSHAs := setupLocalBareFixture(t)
	cacheDir := filepath.Join(t.TempDir(), "git-cache")
	builder := NewLocalExecBuilder(cacheDir, func(_, _ string) string { return bareDir })

	res, err := builder.BuildBatchBranch(context.Background(), BuildBatchRequest{
		Owner:       "gewuyou",
		Repo:        "CoreGrid",
		BaseBranch:  "main",
		BaseSHA:     baseSHA,
		BatchBranch: "mq-batch-2",
		CommitStyle: "squash",
		Items: []BatchPRInput{
			{PRNumber: 1, HeadBranch: "feat-1", HeadSHA: prSHAs[1], Title: "Add A"},
			{PRNumber: 3, HeadBranch: "feat-3", HeadSHA: prSHAs[3], Title: "Add C"},
		},
	})
	if err != nil {
		t.Fatalf("BuildBatchBranch squash failed: %v", err)
	}
	if len(res.Included) != 2 || len(res.Conflicted) != 0 {
		t.Fatalf("unexpected squash result: %+v", res)
	}
	// Verify linear history (each squash commit has 1 parent).
	parents := runGitTest(t, bareDir, "rev-list", "--parents", "-n", "1", res.BatchHeadSHA)
	if len(strings.Fields(parents)) != 2 {
		t.Fatalf("expected single parent for squash commit, got %q", parents)
	}
}

func TestExecBuilderVerifiedFirstParentAndExactSerialCandidate(t *testing.T) {
	ctx := context.Background()
	bareDir, base, shas := setupLocalBareFixture(t)
	workspace := filepath.Join(filepath.Dir(bareDir), "work")
	builder := NewLocalExecBuilder(t.TempDir(), func(_, _ string) string { return bareDir })
	pr := BatchPRInput{PRNumber: 1, HeadBranch: "feat-1", HeadSHA: shas[1], Title: "feat(game): ship"}
	ok, err := builder.HasFirstParent(ctx, "lab", "game", "main", base, pr)
	if err != nil || !ok {
		t.Fatalf("expected base on PR first-parent chain, got %v (%v)", ok, err)
	}
	runGitTest(t, workspace, "push", "origin", "feat-3:main")
	main := shas[3]
	runGitTest(t, workspace, "checkout", "feat-1")
	runGitTest(t, workspace, "merge", "--no-ff", "-m", "Update feature from main", "feat-3")
	runGitTest(t, workspace, "push", "origin", "HEAD:refs/pull/1/head", "HEAD:feat-1")
	if _, err := builder.HasFirstParent(ctx, "lab", "game", "main", main, pr); err == nil {
		t.Fatal("expected stale pinned PR SHA to fail closed")
	}
	pr.HeadSHA = runGitTest(t, workspace, "rev-parse", "HEAD")
	ok, err = builder.HasFirstParent(ctx, "lab", "game", "main", main, pr)
	if err != nil || ok {
		t.Fatalf("main on a second parent must require a candidate; got %v (%v)", ok, err)
	}
	result, err := builder.BuildBatchBranch(ctx, BuildBatchRequest{
		Owner: "lab", Repo: "game", BaseBranch: "main", BaseSHA: main,
		BatchBranch: "mq-batch-1", Items: []BatchPRInput{pr}, SingleCandidate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := runGitTest(t, bareDir, "rev-parse", "refs/heads/mq-batch-1^1"); got != main {
		t.Fatalf("candidate should retain the main first-parent chain; got %s", got)
	}
	if got := runGitTest(t, bareDir, "rev-parse", "refs/heads/mq-batch-1^2"); got != pr.HeadSHA || len(result.Included) != 1 {
		t.Fatalf("single candidate should contain pinned PR SHA; got %s / %+v", got, result)
	}
	if got := runGitTest(t, bareDir, "rev-parse", "refs/heads/feat-1"); got != pr.HeadSHA {
		t.Fatalf("source branch changed: %s", got)
	}
}

func TestExecBuilder_DirectBaseConflictAndCustomBaseRef(t *testing.T) {
	bareDir, _, prSHAs := setupLocalBareFixture(t)
	workspace := filepath.Join(filepath.Dir(bareDir), "work")
	builder := NewLocalExecBuilder(t.TempDir(), func(_, _ string) string { return bareDir })

	// Advance main to PR #1 so PR #2 now directly conflicts with main itself.
	runGitTest(t, workspace, "push", "origin", "feat-1:main")
	newMain := prSHAs[1]

	res, err := builder.BuildBatchBranch(context.Background(), BuildBatchRequest{
		Owner:       "acme",
		Repo:        "app",
		BaseBranch:  "main",
		BaseSHA:     newMain,
		BatchBranch: "mq-batch-base-conflict",
		Items: []BatchPRInput{
			{PRNumber: 2, HeadBranch: "feat-2", HeadSHA: prSHAs[2], Title: "PR 2"},
			{PRNumber: 3, HeadBranch: "feat-3", HeadSHA: prSHAs[3], Title: "PR 3"},
		},
	})
	if err != nil {
		t.Fatalf("BuildBatchBranch failed: %v", err)
	}
	if len(res.Conflicted) != 1 || res.Conflicted[0].PRNumber != 2 {
		t.Fatalf("expected direct base conflict on PR #2, got conflicted=%+v deferred=%+v", res.Conflicted, res.Deferred)
	}
	if len(res.Deferred) != 0 || len(res.Included) != 1 || res.Included[0].PRNumber != 3 {
		t.Fatalf("unexpected included/deferred: included=%+v deferred=%+v", res.Included, res.Deferred)
	}

	// With AllowBaseConflictDefer=true and custom BaseRef (simulating speculative Slot 1 on top of PR #1),
	// conflicting PR #2 must be deferred rather than ejected, while PR #3 builds cleanly on BaseRef.
	specRes, err := builder.BuildBatchBranch(context.Background(), BuildBatchRequest{
		Owner:                  "acme",
		Repo:                   "app",
		BaseBranch:             "main",
		BaseRef:                "refs/pull/1/head",
		BaseSHA:                prSHAs[1],
		BatchBranch:            "mq-batch-train-1",
		SingleCandidate:        true,
		AllowBaseConflictDefer: true,
		Items: []BatchPRInput{
			{PRNumber: 2, HeadBranch: "feat-2", HeadSHA: prSHAs[2], Title: "PR 2"},
			{PRNumber: 3, HeadBranch: "feat-3", HeadSHA: prSHAs[3], Title: "PR 3"},
		},
	})
	if err != nil {
		t.Fatalf("speculative BuildBatchBranch failed: %v", err)
	}
	if len(specRes.Conflicted) != 0 || len(specRes.Deferred) != 1 || specRes.Deferred[0].PRNumber != 2 {
		t.Fatalf("expected PR #2 deferred on speculative base, got conflicted=%+v deferred=%+v", specRes.Conflicted, specRes.Deferred)
	}
	if len(specRes.Included) != 1 || specRes.Included[0].PRNumber != 3 {
		t.Fatalf("expected PR #3 included on speculative slot, got %+v", specRes.Included)
	}
	if gotParent := runGitTest(t, bareDir, "rev-parse", "refs/heads/mq-batch-train-1^1"); gotParent != prSHAs[1] {
		t.Fatalf("expected speculative batch parent %s, got %s", prSHAs[1], gotParent)
	}
}

func TestExecBuilder_SquashEmptyDiffProducesDistinctCommitSHAs(t *testing.T) {
	bareDir, baseSHA, prSHAs := setupLocalBareFixture(t)
	workspace := filepath.Join(filepath.Dir(bareDir), "work")

	// Create PR #4 with the exact same file changes as PR #1 (resulting in an empty staged diff when squashed after PR #1).
	runGitTest(t, workspace, "checkout", "-b", "feat-4", "main")
	if err := os.WriteFile(filepath.Join(workspace, "shared.txt"), []byte("line-1\nfrom-pr-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "a.txt"), []byte("hello from pr1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, workspace, "add", ".")
	runGitTest(t, workspace, "commit", "-m", "feat: duplicate of pr1")
	pr4SHA := runGitTest(t, workspace, "rev-parse", "HEAD")
	runGitTest(t, workspace, "push", "origin", "HEAD:refs/pull/4/head", "HEAD:refs/heads/feat-4")

	builder := NewLocalExecBuilder(t.TempDir(), func(_, _ string) string { return bareDir })
	res, err := builder.BuildBatchBranch(context.Background(), BuildBatchRequest{
		Owner:       "acme",
		Repo:        "app",
		BaseBranch:  "main",
		BaseSHA:     baseSHA,
		BatchBranch: "mq-batch-empty-squash",
		CommitStyle: "squash",
		Items: []BatchPRInput{
			{PRNumber: 1, HeadBranch: "feat-1", HeadSHA: prSHAs[1], Title: "PR 1"},
			{PRNumber: 4, HeadBranch: "feat-4", HeadSHA: pr4SHA, Title: "PR 4 Empty Diff"},
		},
	})
	if err != nil {
		t.Fatalf("BuildBatchBranch squash with empty diff failed: %v", err)
	}
	if len(res.Included) != 2 {
		t.Fatalf("expected both PR #1 and #4 included, got %+v", res.Included)
	}
	if res.Included[0].CommitSHA == "" || res.Included[1].CommitSHA == "" {
		t.Fatalf("expected non-empty commit SHAs: %+v", res.Included)
	}
	if res.Included[0].CommitSHA == res.Included[1].CommitSHA || res.Included[1].CommitSHA == baseSHA {
		t.Fatalf("empty-diff squash commit aliased previous/base SHA: base=%s pr1=%s pr4=%s",
			baseSHA, res.Included[0].CommitSHA, res.Included[1].CommitSHA)
	}
}
