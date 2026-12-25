package scheduler

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/resolver"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func runSchedulerTestGit(t *testing.T, dir string, args ...string) string {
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
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func setupSchedulerGitConflict(t *testing.T, baseFiles, mainFiles, prFiles map[string]string) (bareDir, baseSHA, headSHA string) {
	t.Helper()
	root := t.TempDir()
	bareDir = filepath.Join(root, "origin.git")
	workDir := filepath.Join(root, "seed")
	if err := os.MkdirAll(bareDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o750); err != nil {
		t.Fatal(err)
	}
	runSchedulerTestGit(t, bareDir, "init", "--bare", "--initial-branch=main")
	runSchedulerTestGit(t, workDir, "init", "--initial-branch=main")
	runSchedulerTestGit(t, workDir, "remote", "add", "origin", bareDir)

	writeAll := func(files map[string]string) {
		for rel, content := range files {
			full := filepath.Join(workDir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeAll(baseFiles)
	runSchedulerTestGit(t, workDir, "add", ".")
	runSchedulerTestGit(t, workDir, "commit", "-m", "base")
	runSchedulerTestGit(t, workDir, "push", "-u", "origin", "main")

	runSchedulerTestGit(t, workDir, "checkout", "-b", "feat/lock")
	writeAll(prFiles)
	runSchedulerTestGit(t, workDir, "add", ".")
	runSchedulerTestGit(t, workDir, "commit", "-m", "pr commit")
	headSHA = runSchedulerTestGit(t, workDir, "rev-parse", "HEAD")
	runSchedulerTestGit(t, workDir, "push", "origin", "feat/lock")

	runSchedulerTestGit(t, workDir, "checkout", "main")
	writeAll(mainFiles)
	runSchedulerTestGit(t, workDir, "add", ".")
	runSchedulerTestGit(t, workDir, "commit", "-m", "main commit")
	baseSHA = runSchedulerTestGit(t, workDir, "rev-parse", "HEAD")
	runSchedulerTestGit(t, workDir, "push", "origin", "main")
	return bareDir, baseSHA, headSHA
}

func newAutoResolveHarness(t *testing.T, res resolver.ConflictResolver) (*Engine, *fakeForge, *sqlite.Store) {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "autoresolve.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ff := newFakeForge()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.BatchEnabled = false
	gp.CancelSupersededMainCI = false
	pm, err := policy.NewManager(ctx, st, ff, &config.BootstrapPolicy{Global: gp})
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := NewEngine(st, ff, pm, res, logger)
	eng.cancelPollDelays = []time.Duration{0}
	return eng, ff, st
}

func waitForEngineBG(t *testing.T, eng *Engine) {
	t.Helper()
	waitCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := eng.Wait(waitCtx); err != nil {
		t.Fatalf("eng.Wait timed out: %v", err)
	}
}

func TestAutoResolve_GoSumConflictResolvesAndReturnsToWaitingCI(t *testing.T) {
	bareDir, baseSHA, headSHA := setupSchedulerGitConflict(t,
		map[string]string{"go.sum": "example.com/a v1.0.0 h1:a=\n"},
		map[string]string{"go.sum": "example.com/a v1.0.0 h1:a=\nexample.com/main v1.0.0 h1:m=\n"},
		map[string]string{"go.sum": "example.com/a v1.0.0 h1:a=\nexample.com/pr v1.0.0 h1:p=\n"},
	)
	lockResolver := resolver.NewDeterministicLockfileResolver(resolver.LockfileResolverConfig{
		Enabled:       true,
		WorkDir:       t.TempDir(),
		RemoteURLFunc: func(string) string { return bareDir },
	})

	eng, ff, st := newAutoResolveHarness(t, lockResolver)
	ff.addRepo("acme/app", baseSHA)
	ff.addPR("acme/app", forge.PullRequest{
		Number: 5, HeadBranch: "feat/lock", HeadSHA: headSHA, MergeBase: "old-base", Mergeable: false,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.conflictPRs["acme/app#5"] = true

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	waitForEngineBG(t, eng)

	item, err := st.GetOpenQueueItem(ctx, "acme/app", 5)
	if err != nil || item == nil {
		t.Fatalf("expected PR #5 still open in WAITING_CI, got %+v err=%v", item, err)
	}
	if item.State != domain.StateWaitingCI {
		t.Fatalf("expected StateWaitingCI after auto-resolve, got %s (lastErr=%q)", item.State, item.LastError)
	}
	if item.AutoResolveCount != 1 {
		t.Fatalf("expected AutoResolveCount=1, got %d", item.AutoResolveCount)
	}
	if item.HeadSHA == headSHA || item.HeadSHA == "" || item.BotUpdatedSHA != item.HeadSHA {
		t.Fatalf("expected updated HeadSHA/BotUpdatedSHA, got head=%s bot=%s", item.HeadSHA, item.BotUpdatedSHA)
	}

	resolvedContent := runSchedulerTestGit(t, bareDir, "show", item.HeadSHA+":go.sum")
	if strings.Contains(resolvedContent, "<<<<<<<") || !strings.Contains(resolvedContent, "example.com/main") || !strings.Contains(resolvedContent, "example.com/pr") {
		t.Fatalf("unexpected resolved go.sum content:\n%s", resolvedContent)
	}

	events, _, err := st.ListEvents(ctx, store.EventFilter{RepoFullName: "acme/app", PRNumber: 5, Limit: 20})
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	hasAttempt, hasResolved := false, false
	for _, ev := range events {
		if ev.Kind == string(domain.QueueEventConflictAutoResolve) {
			hasAttempt = true
		}
		if ev.Kind == string(domain.QueueEventConflictResolved) {
			hasResolved = true
		}
	}
	if !hasAttempt || !hasResolved {
		t.Fatalf("expected both conflict_auto_resolve and conflict_resolved events, got %+v", events)
	}
}

func TestAutoResolve_NonLockfileConflictRejectedAndEjected(t *testing.T) {
	bareDir, baseSHA, headSHA := setupSchedulerGitConflict(t,
		map[string]string{"main.go": "package main\nfunc main() { println(0) }\n"},
		map[string]string{"main.go": "package main\nfunc main() { println(1) }\n"},
		map[string]string{"main.go": "package main\nfunc main() { println(2) }\n"},
	)
	lockResolver := resolver.NewDeterministicLockfileResolver(resolver.LockfileResolverConfig{
		Enabled:       true,
		WorkDir:       t.TempDir(),
		RemoteURLFunc: func(string) string { return bareDir },
	})

	eng, ff, st := newAutoResolveHarness(t, lockResolver)
	ff.addRepo("acme/app", baseSHA)
	ff.addPR("acme/app", forge.PullRequest{
		Number: 6, HeadBranch: "feat/lock", HeadSHA: headSHA, MergeBase: "old-base", Mergeable: false,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.conflictPRs["acme/app#6"] = true

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	waitForEngineBG(t, eng)

	if open, _ := st.GetOpenQueueItem(ctx, "acme/app", 6); open != nil {
		t.Fatalf("expected non-lockfile conflict ejected, still open: %+v", open)
	}
	hist, _, err := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: "acme/app", State: string(domain.StateEjected), Limit: 10})
	if err != nil || len(hist) != 1 || hist[0].EjectCategory != domain.EjectConflict {
		t.Fatalf("expected ejected item with EjectConflict, got %+v err=%v", hist, err)
	}
}

type hookResolver struct {
	name      string
	canFn     func(ctx context.Context, req resolver.Request) (bool, string)
	resolveFn func(ctx context.Context, req resolver.Request) (resolver.Result, error)
}

func (h *hookResolver) Name() string { return h.name }
func (h *hookResolver) CanResolve(ctx context.Context, req resolver.Request) (bool, string) {
	if h.canFn != nil {
		return h.canFn(ctx, req)
	}
	return true, ""
}
func (h *hookResolver) Resolve(ctx context.Context, req resolver.Request) (resolver.Result, error) {
	return h.resolveFn(ctx, req)
}

func TestAutoResolve_SecondConflictOnSamePRCycleNeverRetriesAndEjectsImmediately(t *testing.T) {
	var resolveCalls atomic.Int32
	res := &hookResolver{
		name: "deterministic-lockfile",
		resolveFn: func(_ context.Context, _ resolver.Request) (resolver.Result, error) {
			resolveCalls.Add(1)
			return resolver.Result{Resolved: true, NewHead: "resolved-sha-1", Summary: "resolved go.sum"}, nil
		},
	}
	eng, ff, st := newAutoResolveHarness(t, res)
	ff.addRepo("acme/app", "main-1")
	ff.addPR("acme/app", forge.PullRequest{
		Number: 8, HeadBranch: "feat/retry", HeadSHA: "h1", MergeBase: "main-0", Mergeable: false,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.conflictPRs["acme/app#8"] = true

	ctx := context.Background()
	// First conflict -> auto-resolved once (AutoResolveCount becomes 1, state WAITING_CI).
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	waitForEngineBG(t, eng)

	item, _ := st.GetOpenQueueItem(ctx, "acme/app", 8)
	if item == nil || item.State != domain.StateWaitingCI || item.AutoResolveCount != 1 {
		t.Fatalf("expected WAITING_CI with AutoResolveCount=1, got %+v", item)
	}

	// Simulate base advancing again -> PR #8 drifts to UPDATING and hits a 2nd conflict.
	ff.mu.Lock()
	ff.pulls["acme/app#8"].HeadSHA = "resolved-sha-1"
	ff.branches["acme/app:main"] = "main-2"
	ff.mu.Unlock()
	eng.bgMu.Lock()
	eng.bgStopping = false
	eng.bgMu.Unlock()

	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	if resolveCalls.Load() != 1 {
		t.Fatalf("expected resolver invoked strictly once (1-attempt guardrail), got %d calls", resolveCalls.Load())
	}
	if open, _ := st.GetOpenQueueItem(ctx, "acme/app", 8); open != nil {
		t.Fatalf("expected 2nd conflict ejected immediately, still open: %+v", open)
	}
	hist, _, _ := st.ListTerminalQueueItems(ctx, store.HistoryFilter{RepoFullName: "acme/app", State: string(domain.StateEjected), Limit: 10})
	if len(hist) != 1 || hist[0].EjectCategory != domain.EjectConflict || hist[0].AutoResolveCount != 1 {
		t.Fatalf("expected EjectConflict with AutoResolveCount=1, got %+v", hist)
	}
}

func TestAutoResolve_RunsOutsideRepoMutexAndDeduplicatesReconcileTicks(t *testing.T) {
	startedCh := make(chan struct{})
	checkLockCh := make(chan struct{})
	checkedLockCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var resolveCalls atomic.Int32
	var mutexFreeDuringResolve atomic.Bool

	var eng *Engine
	res := &hookResolver{
		name: "deterministic-lockfile",
		resolveFn: func(_ context.Context, _ resolver.Request) (resolver.Result, error) {
			resolveCalls.Add(1)
			close(startedCh)
			<-checkLockCh
			// Verify repoMutex is NOT held while Resolve runs!
			mu := eng.repoMutex("acme/app")
			if mu.TryLock() {
				mutexFreeDuringResolve.Store(true)
				mu.Unlock()
			}
			close(checkedLockCh)
			<-releaseCh
			return resolver.Result{Resolved: true, NewHead: "resolved-sha-async", Summary: "ok"}, nil
		},
	}

	var ff *fakeForge
	var st *sqlite.Store
	eng, ff, st = newAutoResolveHarness(t, res)
	ff.addRepo("acme/app", "main-1")
	ff.addPR("acme/app", forge.PullRequest{
		Number: 9, HeadBranch: "feat/async", HeadSHA: "h9", MergeBase: "main-0", Mergeable: false,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.conflictPRs["acme/app#9"] = true

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}

	select {
	case <-startedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for async resolver worker to start")
	}
	close(checkLockCh)
	select {
	case <-checkedLockCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for repoMutex check inside resolver")
	}

	// While worker is still running, another ReconcileRepo tick MUST acquire repoMutex immediately
	// AND must NOT spawn a duplicate worker!
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatalf("reconcile 2 while resolving: %v", err)
	}
	if resolveCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 resolver worker (deduped per item.ID), got %d", resolveCalls.Load())
	}

	close(releaseCh)
	waitForEngineBG(t, eng)

	if !mutexFreeDuringResolve.Load() {
		t.Fatal("expected repoMutex to be free while Resolve executed")
	}
	item, _ := st.GetOpenQueueItem(ctx, "acme/app", 9)
	if item == nil || item.State != domain.StateWaitingCI || item.HeadSHA != "resolved-sha-async" {
		t.Fatalf("expected item transitioned to WAITING_CI with resolved-sha-async, got %+v", item)
	}
}
