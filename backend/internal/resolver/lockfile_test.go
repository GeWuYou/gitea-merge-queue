package resolver

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test Author",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test Author",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func writeTestFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

type testBareRepoFixture struct {
	bareDir string
	workDir string
	baseSHA string
	headSHA string
}

func setupConflictFixture(t *testing.T, baseFiles, mainUpdates, prUpdates map[string]string) testBareRepoFixture {
	t.Helper()
	root := t.TempDir()
	bareDir := filepath.Join(root, "origin.git")
	workDir := filepath.Join(root, "seed")
	if err := os.MkdirAll(bareDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o750); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, bareDir, "init", "--bare", "--initial-branch=main")
	runTestGit(t, workDir, "init", "--initial-branch=main")
	runTestGit(t, workDir, "remote", "add", "origin", bareDir)

	for rel, body := range baseFiles {
		writeTestFile(t, workDir, rel, body)
	}
	runTestGit(t, workDir, "add", ".")
	runTestGit(t, workDir, "commit", "-m", "initial")
	runTestGit(t, workDir, "push", "-u", "origin", "main")

	// Create PR branch from initial commit.
	runTestGit(t, workDir, "checkout", "-b", "feat/pr-7")
	for rel, body := range prUpdates {
		writeTestFile(t, workDir, rel, body)
	}
	runTestGit(t, workDir, "add", ".")
	runTestGit(t, workDir, "commit", "-m", "pr changes")
	headSHA := runTestGit(t, workDir, "rev-parse", "HEAD")
	runTestGit(t, workDir, "push", "origin", "feat/pr-7")

	// Advance main with conflicting changes.
	runTestGit(t, workDir, "checkout", "main")
	for rel, body := range mainUpdates {
		writeTestFile(t, workDir, rel, body)
	}
	runTestGit(t, workDir, "add", ".")
	runTestGit(t, workDir, "commit", "-m", "main changes")
	baseSHA := runTestGit(t, workDir, "rev-parse", "HEAD")
	runTestGit(t, workDir, "push", "origin", "main")

	return testBareRepoFixture{
		bareDir: bareDir,
		workDir: workDir,
		baseSHA: baseSHA,
		headSHA: headSHA,
	}
}

func TestIsAllowedLockfile(t *testing.T) {
	allowed := []string{"go.sum", "backend/go.sum", "frontend/package-lock.json", "web/pnpm-lock.yaml", "crates/Cargo.lock"}
	for _, f := range allowed {
		if !IsAllowedLockfile(f) {
			t.Errorf("expected %q to be allowed", f)
		}
	}
	disallowed := []string{"main.go", "go.mod", "package.json", "Cargo.toml", "yarn.lock", "GO.SUM", "go.sum.bak", ""}
	for _, f := range disallowed {
		if IsAllowedLockfile(f) {
			t.Errorf("expected %q to be rejected", f)
		}
	}
}

func TestDeterministicLockfileResolver_CanResolveValidation(t *testing.T) {
	ctx := context.Background()
	validReq := Request{
		RepoFullName: "acme/app",
		PRNumber:     7,
		BaseBranch:   "main",
		HeadBranch:   "feat/pr-7",
		BaseSHA:      "aaa",
		HeadSHA:      "bbb",
	}

	disabled := NewDeterministicLockfileResolver(LockfileResolverConfig{Enabled: false, BaseURL: "https://gitea.local"})
	if ok, _ := disabled.CanResolve(ctx, validReq); ok {
		t.Fatal("disabled resolver must return CanResolve=false")
	}

	enabled := NewDeterministicLockfileResolver(LockfileResolverConfig{Enabled: true, BaseURL: "https://gitea.local"})
	if ok, reason := enabled.CanResolve(ctx, validReq); !ok {
		t.Fatalf("expected CanResolve=true, got reason=%q", reason)
	}

	badReq := validReq
	badReq.PRNumber = 0
	if ok, _ := enabled.CanResolve(ctx, badReq); ok {
		t.Fatal("PRNumber=0 must fail CanResolve")
	}
}

func TestDeterministicLockfileResolver_ResolvesGoSumConflictCleanly(t *testing.T) {
	fix := setupConflictFixture(t,
		map[string]string{
			"go.sum": "example.com/base v1.0.0 h1:base=\n",
		},
		map[string]string{
			"go.sum": "example.com/base v1.0.0 h1:base=\nexample.com/from-main v1.2.0 h1:main=\n",
		},
		map[string]string{
			"go.sum": "example.com/base v1.0.0 h1:base=\nexample.com/from-pr v1.1.0 h1:pr=\n",
		},
	)

	var regenCalls []string
	res := NewDeterministicLockfileResolver(LockfileResolverConfig{
		Enabled:       true,
		WorkDir:       t.TempDir(),
		RemoteURLFunc: func(string) string { return fix.bareDir },
		CommandRunner: func(_ context.Context, _ string, name string, args ...string) (string, error) {
			regenCalls = append(regenCalls, name+" "+strings.Join(args, " "))
			return "", nil
		},
	})

	out, err := res.Resolve(context.Background(), Request{
		RepoFullName: "acme/app",
		PRNumber:     7,
		BaseBranch:   "main",
		HeadBranch:   "feat/pr-7",
		BaseSHA:      fix.baseSHA,
		HeadSHA:      fix.headSHA,
	})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if !out.Resolved || out.NewHead == "" || out.NewHead == fix.headSHA {
		t.Fatalf("expected resolved result with new head SHA, got %+v", out)
	}
	if len(regenCalls) != 1 || regenCalls[0] != "go mod tidy" {
		t.Fatalf("expected go mod tidy regen hook called once, got %v", regenCalls)
	}

	// Verify bare remote branch moved to out.NewHead, commit message matches, and go.sum contains sorted union with zero markers.
	remoteHead := runTestGit(t, fix.bareDir, "rev-parse", "refs/heads/feat/pr-7")
	if remoteHead != out.NewHead {
		t.Fatalf("remote head %s != reported NewHead %s", remoteHead, out.NewHead)
	}
	commitMsg := runTestGit(t, fix.bareDir, "log", "-1", "--pretty=%s", out.NewHead)
	if commitMsg != "[mq-auto-resolve] resolve mechanical lockfile conflict for PR #7" {
		t.Fatalf("unexpected commit message: %q", commitMsg)
	}
	content := runTestGit(t, fix.bareDir, "show", out.NewHead+":go.sum")
	wantLines := []string{
		"example.com/base v1.0.0 h1:base=",
		"example.com/from-main v1.2.0 h1:main=",
		"example.com/from-pr v1.1.0 h1:pr=",
	}
	if content != strings.Join(wantLines, "\n") {
		t.Fatalf("unexpected resolved go.sum content:\n%s", content)
	}
	if strings.Contains(content, "<<<<<<<") || strings.Contains(content, "=======") || strings.Contains(content, ">>>>>>>") {
		t.Fatalf("conflict markers found in resolved go.sum:\n%s", content)
	}
}

func TestDeterministicLockfileResolver_RejectsNonLockfileConflict(t *testing.T) {
	fix := setupConflictFixture(t,
		map[string]string{
			"main.go": "package main\nfunc main() { println(\"base\") }\n",
			"go.sum":  "example.com/base v1.0.0 h1:base=\n",
		},
		map[string]string{
			"main.go": "package main\nfunc main() { println(\"main\") }\n",
			"go.sum":  "example.com/base v1.0.0 h1:base=\nexample.com/main v1.0.0 h1:m=\n",
		},
		map[string]string{
			"main.go": "package main\nfunc main() { println(\"pr\") }\n",
			"go.sum":  "example.com/base v1.0.0 h1:base=\nexample.com/pr v1.0.0 h1:p=\n",
		},
	)

	res := NewDeterministicLockfileResolver(LockfileResolverConfig{
		Enabled:       true,
		WorkDir:       t.TempDir(),
		RemoteURLFunc: func(string) string { return fix.bareDir },
	})

	out, err := res.Resolve(context.Background(), Request{
		RepoFullName: "acme/app",
		PRNumber:     7,
		BaseBranch:   "main",
		HeadBranch:   "feat/pr-7",
		BaseSHA:      fix.baseSHA,
		HeadSHA:      fix.headSHA,
	})
	if err != nil {
		t.Fatalf("unexpected error on non-lockfile rejection: %v", err)
	}
	if out.Resolved || out.SkippedBy != "non_lockfile_conflict" {
		t.Fatalf("expected non_lockfile_conflict skip, got %+v", out)
	}
	// Remote PR branch must remain untouched!
	remoteHead := runTestGit(t, fix.bareDir, "rev-parse", "refs/heads/feat/pr-7")
	if remoteHead != fix.headSHA {
		t.Fatalf("remote branch must remain untouched (%s), got %s", fix.headSHA, remoteHead)
	}
}

func TestDeterministicLockfileResolver_ResolvesPackageLockWithTheirsAndRegen(t *testing.T) {
	fix := setupConflictFixture(t,
		map[string]string{
			"frontend/package-lock.json": `{"lockfileVersion": 3, "name": "base"}` + "\n",
		},
		map[string]string{
			"frontend/package-lock.json": `{"lockfileVersion": 3, "name": "main"}` + "\n",
		},
		map[string]string{
			"frontend/package-lock.json": `{"lockfileVersion": 3, "name": "pr"}` + "\n",
		},
	)

	var regenCmd string
	res := NewDeterministicLockfileResolver(LockfileResolverConfig{
		Enabled:       true,
		WorkDir:       t.TempDir(),
		RemoteURLFunc: func(string) string { return fix.bareDir },
		CommandRunner: func(_ context.Context, _ string, name string, args ...string) (string, error) {
			regenCmd = name + " " + strings.Join(args, " ")
			return "", nil
		},
	})

	out, err := res.Resolve(context.Background(), Request{
		RepoFullName: "acme/app",
		PRNumber:     7,
		BaseBranch:   "main",
		HeadBranch:   "feat/pr-7",
		BaseSHA:      fix.baseSHA,
		HeadSHA:      fix.headSHA,
	})
	if err != nil || !out.Resolved {
		t.Fatalf("expected package-lock.json resolved cleanly, got out=%+v err=%v", out, err)
	}
	if regenCmd != "npm install --package-lock-only --ignore-scripts" {
		t.Fatalf("unexpected npm regen command: %q", regenCmd)
	}
	content := runTestGit(t, fix.bareDir, "show", out.NewHead+":frontend/package-lock.json")
	if !strings.Contains(content, `"main"`) {
		t.Fatalf("expected --theirs (main) lockfile content, got %s", content)
	}
}

func TestDeterministicLockfileResolver_RejectsExceedingMaxConflictedFiles(t *testing.T) {
	fix := setupConflictFixture(t,
		map[string]string{
			"a/go.sum": "base\n",
			"b/go.sum": "base\n",
		},
		map[string]string{
			"a/go.sum": "base\nmain-a\n",
			"b/go.sum": "base\nmain-b\n",
		},
		map[string]string{
			"a/go.sum": "base\npr-a\n",
			"b/go.sum": "base\npr-b\n",
		},
	)

	res := NewDeterministicLockfileResolver(LockfileResolverConfig{
		Enabled:            true,
		WorkDir:            t.TempDir(),
		MaxConflictedFiles: 1,
		RemoteURLFunc:      func(string) string { return fix.bareDir },
	})

	out, err := res.Resolve(context.Background(), Request{
		RepoFullName: "acme/app",
		PRNumber:     7,
		BaseBranch:   "main",
		HeadBranch:   "feat/pr-7",
		BaseSHA:      fix.baseSHA,
		HeadSHA:      fix.headSHA,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Resolved || out.SkippedBy != "non_lockfile_conflict" {
		t.Fatalf("expected rejection when conflicted files exceed max, got %+v", out)
	}
}
