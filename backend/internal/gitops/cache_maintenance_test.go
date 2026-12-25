package gitops

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func runGitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestPruneRepoCacheAndListCacheDirs(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	bareDir := filepath.Join(tmp, "remote.git")
	workDir := filepath.Join(tmp, "work")
	cacheDir := filepath.Join(tmp, "cache")

	runGitCmd(t, tmp, "init", "--bare", bareDir)
	runGitCmd(t, tmp, "clone", bareDir, workDir)
	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, workDir, "add", "README.md")
	runGitCmd(t, workDir, "commit", "-m", "init")
	runGitCmd(t, workDir, "branch", "-M", "main")
	runGitCmd(t, workDir, "push", "-u", "origin", "main")
	baseSHA := runGitCmd(t, workDir, "rev-parse", "HEAD")

	// Create two PR branches and expose refs/pull/<n>/head on the bare remote.
	makePR := func(num string, file, content string) string {
		runGitCmd(t, workDir, "checkout", "-B", "pr-"+num, baseSHA)
		if err := os.WriteFile(filepath.Join(workDir, file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, workDir, "add", file)
		runGitCmd(t, workDir, "commit", "-m", "pr "+num)
		sha := runGitCmd(t, workDir, "rev-parse", "HEAD")
		runGitCmd(t, workDir, "push", "origin", "HEAD:refs/pull/"+num+"/head")
		return sha
	}
	pr1SHA := makePR("1", "a.txt", "alpha\n")
	pr2SHA := makePR("2", "b.txt", "beta\n")

	builder := NewLocalExecBuilder(cacheDir, func(_, _ string) string { return bareDir })
	for _, branch := range []string{"mq-batch-old1", "mq-batch-old2"} {
		if _, err := builder.BuildBatchBranch(ctx, BuildBatchRequest{
			Owner:       "acme",
			Repo:        "app",
			BaseBranch:  "main",
			BaseSHA:     baseSHA,
			BatchBranch: branch,
			CommitStyle: "merge",
			Items: []BatchPRInput{
				{PRNumber: 1, HeadBranch: "pr-1", HeadSHA: pr1SHA, Title: "PR 1"},
				{PRNumber: 2, HeadBranch: "pr-2", HeadSHA: pr2SHA, Title: "PR 2"},
			},
		}); err != nil {
			t.Fatalf("BuildBatchBranch %s: %v", branch, err)
		}
	}

	res, err := builder.PruneRepoCache(ctx, "acme", "app", true)
	if err != nil {
		t.Fatalf("PruneRepoCache: %v", err)
	}
	if res.PrunedRefs < 4 || !res.RanGC {
		t.Fatalf("expected >=4 pruned refs and RanGC=true, got %+v", res)
	}

	repoCache := filepath.Join(cacheDir, builder.SanitizedRepoDir("acme", "app"))
	if leftover := runGitCmd(t, repoCache, "for-each-ref", "--format=%(refname)", "refs/heads/mq-batch-*", "refs/mq/pr-*"); leftover != "" {
		t.Fatalf("expected stale refs deleted, still found:\n%s", leftover)
	}
	if gotBase := runGitCmd(t, repoCache, "rev-parse", "refs/mq/base"); gotBase != baseSHA {
		t.Fatalf("expected refs/mq/base preserved at %s, got %s", baseSHA, gotBase)
	}

	entries, err := builder.ListCacheDirs()
	if err != nil || len(entries) != 1 || entries[0].SizeBytes <= 0 {
		t.Fatalf("unexpected ListCacheDirs result: %+v err=%v", entries, err)
	}

	// Subsequent BuildBatchBranch must still work cleanly after pruning + GC.
	if _, err := builder.BuildBatchBranch(ctx, BuildBatchRequest{
		Owner:           "acme",
		Repo:            "app",
		BaseBranch:      "main",
		BaseSHA:         baseSHA,
		BatchBranch:     "mq-batch-after-gc",
		CommitStyle:     "merge",
		SingleCandidate: true,
		Items:           []BatchPRInput{{PRNumber: 1, HeadBranch: "pr-1", HeadSHA: pr1SHA, Title: "PR 1"}},
	}); err != nil {
		t.Fatalf("BuildBatchBranch after GC: %v", err)
	}

	// RemoveCacheDir must reject path traversal attempts.
	if err := builder.RemoveCacheDir("../escape"); err == nil {
		t.Fatalf("expected error on traversal dir name")
	}
	if err := builder.RemoveCacheDir(entries[0].DirName); err != nil {
		t.Fatalf("RemoveCacheDir: %v", err)
	}
	entriesAfter, err := builder.ListCacheDirs()
	if err != nil || len(entriesAfter) != 0 {
		t.Fatalf("expected 0 cache dirs after remove, got %+v err=%v", entriesAfter, err)
	}
}

func assertStaleGCPIDRemoved(t *testing.T, repoDir, pidPath, label, content string, now time.Time) {
	t.Helper()
	if err := os.WriteFile(pidPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, err := cleanStaleGCPID(repoDir, now)
	if err != nil || !removed {
		t.Fatalf("expected %s gc.pid removed, got removed=%v err=%v", label, removed, err)
	}
	if _, statErr := os.Stat(pidPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected %s gc.pid deleted, statErr=%v", label, statErr)
	}
}

func TestCleanStaleGCPIDAndGracefulCancel(t *testing.T) {
	tmp := t.TempDir()
	gitDir := filepath.Join(tmp, ".git")
	if err := os.MkdirAll(gitDir, 0o750); err != nil {
		t.Fatal(err)
	}
	pidPath := filepath.Join(gitDir, "gc.pid")
	host, _ := os.Hostname()
	now := time.Now().UTC()

	assertStaleGCPIDRemoved(t, tmp, pidPath, "dead-pid", fmt.Sprintf("9999999 %s\n", host), now)
	assertStaleGCPIDRemoved(t, tmp, pidPath, "own-pid", fmt.Sprintf("%d %s\n", os.Getpid(), host), now)
	assertStaleGCPIDRemoved(t, tmp, pidPath, "different-host", "12345 old-container-hostname\n", now)
	assertStaleGCPIDRemoved(t, tmp, pidPath, "corrupt", "not-a-pid\n", now)

	testCleanStaleGCPIDNonGitProcess(t, tmp, pidPath, host, now)

	cmd := exec.CommandContext(context.Background(), "git", "version")
	configureGracefulCancel(cmd)
	if cmd.WaitDelay != 5*time.Second {
		t.Fatalf("expected WaitDelay=5s, got %v", cmd.WaitDelay)
	}
	if runtime.GOOS != "windows" && cmd.Cancel == nil {
		t.Fatal("expected non-nil graceful Cancel hook on Unix")
	}
}

func testCleanStaleGCPIDNonGitProcess(t *testing.T, repoDir, pidPath, host string, now time.Time) {
	t.Helper()
	if runtime.GOOS != "linux" {
		return
	}
	sleepCmd := exec.Command("sleep", "5")
	if err := sleepCmd.Start(); err != nil {
		return
	}
	t.Cleanup(func() {
		_ = sleepCmd.Process.Kill()
		_ = sleepCmd.Wait()
	})
	assertStaleGCPIDRemoved(t, repoDir, pidPath, "non-git-live-pid", fmt.Sprintf("%d %s\n", sleepCmd.Process.Pid, host), now)
}
