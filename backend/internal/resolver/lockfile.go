package resolver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	defaultMaxConflictedFiles = 4
	defaultResolveTimeout     = 90 * time.Second
	defaultGitAuthUsername    = "x-access-token"
	defaultPRRefFormat        = "refs/pull/%d/head"
	defaultAuthorName         = "MergeRail Bot"
	defaultAuthorEmail        = "mergerail-bot@noreply.localhost"
)

var allowedLockfileBasenames = map[string]struct{}{
	"go.sum":            {},
	"package-lock.json": {},
	"pnpm-lock.yaml":    {},
	"Cargo.lock":        {},
}

// CommandRunner executes an external lockfile regeneration command inside dir.
type CommandRunner func(ctx context.Context, dir, name string, args ...string) (string, error)

// LockfileResolverConfig configures a DeterministicLockfileResolver instance.
type LockfileResolverConfig struct {
	Enabled            bool
	WorkDir            string
	BaseURL            string
	RemoteURLFunc      func(repoFullName string) string
	Token              string
	PRRefFormat        string
	GitAuthUsername    string
	AuthorName         string
	AuthorEmail        string
	MaxConflictedFiles int
	Timeout            time.Duration
	GitBin             string
	CommandRunner      CommandRunner
}

// DeterministicLockfileResolver resolves merge conflicts restricted strictly to mechanical lockfiles.
type DeterministicLockfileResolver struct {
	LockfileResolverConfig
}

// NewDeterministicLockfileResolver creates a DeterministicLockfileResolver from cfg.
func NewDeterministicLockfileResolver(cfg LockfileResolverConfig) *DeterministicLockfileResolver {
	return &DeterministicLockfileResolver{LockfileResolverConfig: cfg}
}

// IsAllowedLockfile reports whether filePath's basename is on the strict mechanical lockfile allowlist.
func IsAllowedLockfile(filePath string) bool {
	cleaned := strings.TrimSpace(strings.ReplaceAll(filePath, "\\", "/"))
	if cleaned == "" {
		return false
	}
	_, ok := allowedLockfileBasenames[path.Base(cleaned)]
	return ok
}

// Name returns the stable identifier for the deterministic mechanical lockfile resolver.
func (*DeterministicLockfileResolver) Name() string {
	return "deterministic-lockfile"
}

// CanResolve validates resolver readiness and required request inputs before attempting resolution.
func (r *DeterministicLockfileResolver) CanResolve(_ context.Context, req Request) (bool, string) {
	if r == nil || !r.Enabled {
		return false, "lockfile conflict resolver is disabled"
	}
	if r.RemoteURLFunc == nil && strings.TrimSpace(r.BaseURL) == "" {
		return false, "forge base URL is not configured"
	}
	owner, repo, ok := splitRepoName(req.RepoFullName)
	if !ok || owner == "" || repo == "" {
		return false, "invalid repository full name"
	}
	if req.PRNumber <= 0 {
		return false, "invalid pull request number"
	}
	if strings.TrimSpace(req.BaseBranch) == "" || strings.TrimSpace(req.HeadBranch) == "" {
		return false, "base and head branches are required"
	}
	if strings.TrimSpace(req.BaseSHA) == "" || strings.TrimSpace(req.HeadSHA) == "" {
		return false, "base and head SHAs are required"
	}
	return true, ""
}

// Resolve attempts deterministic mechanical lockfile conflict resolution in an isolated temp git worktree.
func (r *DeterministicLockfileResolver) Resolve(ctx context.Context, req Request) (Result, error) {
	if ok, reason := r.CanResolve(ctx, req); !ok {
		return Result{Resolved: false, SkippedBy: "disabled_or_invalid", Summary: reason}, nil
	}

	runCtx, cancel := context.WithTimeout(ctx, r.effectiveTimeout())
	defer cancel()

	tmpDir, cleanup, err := r.createTempWorktree()
	if err != nil {
		return Result{Resolved: false, Summary: err.Error()}, err
	}
	defer cleanup()

	if err := r.prepareAndFetch(runCtx, tmpDir, req); err != nil {
		return Result{Resolved: false, Summary: err.Error()}, err
	}
	if _, err := r.runGit(runCtx, tmpDir, false, "checkout", "-B", "mq-auto-resolve", req.HeadSHA); err != nil {
		return Result{Resolved: false, Summary: err.Error()}, fmt.Errorf("checkout head %s: %w", req.HeadSHA, err)
	}

	_, mergeErr := r.runGit(runCtx, tmpDir, false, "merge", "--no-commit", "--no-ff", req.BaseSHA)
	conflicted, listErr := r.listConflictedFiles(runCtx, tmpDir)
	if listErr != nil {
		r.abortMergeBestEffort(runCtx, tmpDir)
		return Result{Resolved: false, Summary: listErr.Error()}, listErr
	}
	if mergeErr == nil || len(conflicted) == 0 {
		r.abortMergeBestEffort(runCtx, tmpDir)
		return Result{Resolved: false, SkippedBy: "no_conflict", Summary: "merge produced no unmerged lockfile conflicts"}, nil
	}
	if skipRes, rejected := r.validateConflictedFiles(conflicted); rejected {
		r.abortMergeBestEffort(runCtx, tmpDir)
		return skipRes, nil
	}

	if err := r.resolveAllLockfiles(runCtx, tmpDir, conflicted); err != nil {
		r.abortMergeBestEffort(runCtx, tmpDir)
		return Result{Resolved: false, Summary: err.Error()}, err
	}
	if err := r.verifyCleanResolution(runCtx, tmpDir, conflicted); err != nil {
		r.abortMergeBestEffort(runCtx, tmpDir)
		return Result{Resolved: false, SkippedBy: "conflict_markers_remaining", Summary: err.Error()}, err
	}

	newHead, err := r.commitAndPushResolution(runCtx, tmpDir, req)
	if err != nil {
		return Result{Resolved: false, Summary: err.Error()}, err
	}
	return Result{
		Resolved: true,
		NewHead:  newHead,
		Summary:  fmt.Sprintf("Resolved %d lockfile conflict(s): %s", len(conflicted), strings.Join(conflicted, ", ")),
	}, nil
}

func (r *DeterministicLockfileResolver) createTempWorktree() (string, func(), error) {
	base := strings.TrimSpace(r.WorkDir)
	if base != "" {
		if err := os.MkdirAll(base, 0o750); err != nil {
			return "", nil, fmt.Errorf("create resolver work dir: %w", err)
		}
	}
	tmpDir, err := os.MkdirTemp(base, "mq-resolve-*")
	if err != nil {
		return "", nil, fmt.Errorf("create temp git worktree: %w", err)
	}
	return tmpDir, func() { _ = os.RemoveAll(tmpDir) }, nil
}

func (r *DeterministicLockfileResolver) prepareAndFetch(ctx context.Context, tmpDir string, req Request) error {
	if _, err := r.runGit(ctx, tmpDir, false, "init", "--quiet"); err != nil {
		return fmt.Errorf("git init: %w", err)
	}
	if _, err := r.runGit(ctx, tmpDir, false, "remote", "add", "origin", r.resolveRemoteURL(req.RepoFullName)); err != nil {
		return fmt.Errorf("git remote add: %w", err)
	}
	_, _ = r.runGit(ctx, tmpDir, false, "config", "user.name", defaultStr(r.AuthorName, defaultAuthorName))
	_, _ = r.runGit(ctx, tmpDir, false, "config", "user.email", defaultStr(r.AuthorEmail, defaultAuthorEmail))

	baseSpec := fmt.Sprintf("+refs/heads/%s:refs/mq/base", req.BaseBranch)
	headSpec := fmt.Sprintf("+refs/heads/%s:refs/mq/head", req.HeadBranch)
	if _, err := r.runGit(ctx, tmpDir, true, "fetch", "--no-tags", "origin", baseSpec, headSpec); err != nil {
		prSpec := fmt.Sprintf("+%s:refs/mq/head", fmt.Sprintf(defaultStr(r.PRRefFormat, defaultPRRefFormat), req.PRNumber))
		if _, fallbackErr := r.runGit(ctx, tmpDir, true, "fetch", "--no-tags", "origin", baseSpec, prSpec); fallbackErr != nil {
			return fmt.Errorf("git fetch base/head refs: %w", err)
		}
	}
	if err := r.verifyFetchedSHA(ctx, tmpDir, "refs/mq/base", req.BaseSHA); err != nil {
		return err
	}
	return r.verifyFetchedSHA(ctx, tmpDir, "refs/mq/head", req.HeadSHA)
}

func (r *DeterministicLockfileResolver) verifyFetchedSHA(ctx context.Context, tmpDir, ref, expected string) error {
	actual, err := r.runGit(ctx, tmpDir, false, "rev-parse", ref)
	if err != nil {
		return fmt.Errorf("rev-parse %s: %w", ref, err)
	}
	if !strings.EqualFold(strings.TrimSpace(actual), strings.TrimSpace(expected)) {
		return fmt.Errorf("ref %s moved before auto-resolve (expected %s, got %s)", ref, expected, actual)
	}
	return nil
}

func (r *DeterministicLockfileResolver) listConflictedFiles(ctx context.Context, tmpDir string) ([]string, error) {
	out, err := r.runGit(ctx, tmpDir, false, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil, fmt.Errorf("list conflicted files: %w", err)
	}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.TrimSpace(line)
		if f != "" {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	return files, nil
}

func (r *DeterministicLockfileResolver) validateConflictedFiles(conflicted []string) (Result, bool) {
	maxFiles := r.MaxConflictedFiles
	if maxFiles <= 0 {
		maxFiles = defaultMaxConflictedFiles
	}
	if len(conflicted) > maxFiles {
		return Result{
			Resolved:  false,
			SkippedBy: "non_lockfile_conflict",
			Summary:   fmt.Sprintf("conflicted file count %d exceeds limit %d", len(conflicted), maxFiles),
		}, true
	}
	for _, f := range conflicted {
		if !IsAllowedLockfile(f) {
			return Result{
				Resolved:  false,
				SkippedBy: "non_lockfile_conflict",
				Summary:   fmt.Sprintf("conflicted file %q is not an allowlisted mechanical lockfile", f),
			}, true
		}
	}
	return Result{}, false
}

func (r *DeterministicLockfileResolver) resolveAllLockfiles(ctx context.Context, tmpDir string, conflicted []string) error {
	for _, relPath := range conflicted {
		if err := r.resolveOneLockfile(ctx, tmpDir, relPath); err != nil {
			return err
		}
		if _, err := r.runGit(ctx, tmpDir, false, "add", "--", relPath); err != nil {
			return fmt.Errorf("git add %s: %w", relPath, err)
		}
	}
	return nil
}

func (r *DeterministicLockfileResolver) resolveOneLockfile(ctx context.Context, tmpDir, relPath string) error {
	fullPath, err := safeJoinUnder(tmpDir, relPath)
	if err != nil {
		return err
	}
	base := path.Base(strings.ReplaceAll(relPath, "\\", "/"))
	switch base {
	case "go.sum":
		return r.resolveGoSum(ctx, tmpDir, relPath, fullPath)
	case "package-lock.json", "pnpm-lock.yaml", "Cargo.lock":
		if _, err := r.runGit(ctx, tmpDir, false, "checkout", "--theirs", "--", relPath); err != nil {
			return fmt.Errorf("git checkout --theirs %s: %w", relPath, err)
		}
		return r.runOptionalLockfileRegen(ctx, filepath.Dir(fullPath), base)
	default:
		return fmt.Errorf("unsupported lockfile %q", relPath)
	}
}

func (r *DeterministicLockfileResolver) resolveGoSum(ctx context.Context, tmpDir, relPath, fullPath string) error {
	ours, err := r.runGitRaw(ctx, tmpDir, false, "show", ":2:"+relPath)
	if err != nil {
		return fmt.Errorf("read ours %s: %w", relPath, err)
	}
	theirs, err := r.runGitRaw(ctx, tmpDir, false, "show", ":3:"+relPath)
	if err != nil {
		return fmt.Errorf("read theirs %s: %w", relPath, err)
	}
	merged := mergeGoSumLines(ours, theirs)
	if err := os.WriteFile(fullPath, []byte(merged), 0o600); err != nil {
		return fmt.Errorf("write resolved %s: %w", relPath, err)
	}
	return r.runOptionalLockfileRegen(ctx, filepath.Dir(fullPath), "go.sum")
}

func mergeGoSumLines(ours, theirs string) string {
	seen := make(map[string]struct{})
	lines := make([]string, 0)
	for _, src := range []string{ours, theirs} {
		scanner := bufio.NewScanner(strings.NewReader(src))
		for scanner.Scan() {
			ln := strings.TrimSpace(scanner.Text())
			if ln == "" {
				continue
			}
			if _, ok := seen[ln]; !ok {
				seen[ln] = struct{}{}
				lines = append(lines, ln)
			}
		}
	}
	sort.Strings(lines)
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

func (r *DeterministicLockfileResolver) runOptionalLockfileRegen(ctx context.Context, fileDir, lockfileName string) error {
	if r.CommandRunner == nil {
		return nil
	}
	regenCmds := map[string][]string{
		"go.sum":            {"go", "mod", "tidy"},
		"package-lock.json": {"npm", "install", "--package-lock-only", "--ignore-scripts"},
		"pnpm-lock.yaml":    {"pnpm", "install", "--lockfile-only", "--ignore-scripts"},
		"Cargo.lock":        {"cargo", "generate-lockfile"},
	}
	argv := regenCmds[lockfileName]
	if len(argv) == 0 {
		return nil
	}
	if _, err := r.CommandRunner(ctx, fileDir, argv[0], argv[1:]...); err != nil {
		return fmt.Errorf("regenerate %s via %s: %w", lockfileName, argv[0], err)
	}
	return nil
}

func (r *DeterministicLockfileResolver) verifyCleanResolution(ctx context.Context, tmpDir string, resolvedFiles []string) error {
	remaining, err := r.listConflictedFiles(ctx, tmpDir)
	if err != nil {
		return err
	}
	if len(remaining) > 0 {
		return fmt.Errorf("unmerged files remain after resolution: %s", strings.Join(remaining, ", "))
	}
	if _, err := r.runGit(ctx, tmpDir, false, "diff", "--cached", "--check"); err != nil {
		return fmt.Errorf("git diff --cached --check failed: %w", err)
	}
	if _, err := r.runGit(ctx, tmpDir, false, "diff", "--check"); err != nil {
		return fmt.Errorf("git diff --check failed: %w", err)
	}
	for _, relPath := range resolvedFiles {
		fullPath, err := safeJoinUnder(tmpDir, relPath)
		if err != nil {
			return err
		}
		if err := scanFileForConflictMarkers(fullPath, relPath); err != nil {
			return err
		}
	}
	return nil
}

func scanFileForConflictMarkers(fullPath, relPath string) error {
	data, err := os.ReadFile(fullPath) //nolint:gosec // G304: fullPath is validated by safeJoinUnder
	if err != nil {
		return fmt.Errorf("scan resolved file %s: %w", relPath, err)
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := scanner.Text()
		if hasConflictMarkerLine(line) {
			return fmt.Errorf("conflict marker found in %s at line %d", relPath, lineNo)
		}
	}
	return scanner.Err()
}

func hasConflictMarkerLine(line string) bool {
	return strings.HasPrefix(line, "<<<<<<<") ||
		line == "=======" ||
		strings.HasPrefix(line, "======= ") ||
		strings.HasPrefix(line, ">>>>>>>")
}

func (r *DeterministicLockfileResolver) commitAndPushResolution(ctx context.Context, tmpDir string, req Request) (string, error) {
	msg := fmt.Sprintf("[mq-auto-resolve] resolve mechanical lockfile conflict for PR #%d", req.PRNumber)
	if _, err := r.runGit(ctx, tmpDir, false, "commit", "--no-verify", "-m", msg); err != nil {
		return "", fmt.Errorf("git commit auto-resolve: %w", err)
	}
	newHead, err := r.runGit(ctx, tmpDir, false, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("rev-parse new HEAD: %w", err)
	}
	newHead = strings.TrimSpace(newHead)
	lease := fmt.Sprintf("--force-with-lease=refs/heads/%s:%s", req.HeadBranch, req.HeadSHA)
	refSpec := fmt.Sprintf("HEAD:refs/heads/%s", req.HeadBranch)
	if _, err := r.runGit(ctx, tmpDir, true, "push", lease, "origin", refSpec); err != nil {
		return "", fmt.Errorf("git push auto-resolve branch %s: %w", req.HeadBranch, err)
	}
	return newHead, nil
}

func (r *DeterministicLockfileResolver) abortMergeBestEffort(ctx context.Context, tmpDir string) {
	_, _ = r.runGit(ctx, tmpDir, false, "merge", "--abort")
}

func (r *DeterministicLockfileResolver) effectiveTimeout() time.Duration {
	if r.Timeout > 0 {
		return r.Timeout
	}
	return defaultResolveTimeout
}

func (r *DeterministicLockfileResolver) resolveRemoteURL(repoFullName string) string {
	if r.RemoteURLFunc != nil {
		return r.RemoteURLFunc(repoFullName)
	}
	base := strings.TrimRight(strings.TrimSpace(r.BaseURL), "/")
	base = strings.TrimSuffix(base, "/api/v1")
	return fmt.Sprintf("%s/%s.git", base, strings.TrimPrefix(strings.TrimSpace(repoFullName), "/"))
}

func (r *DeterministicLockfileResolver) runGit(ctx context.Context, dir string, withAuth bool, args ...string) (string, error) {
	out, err := r.runGitRaw(ctx, dir, withAuth, args...)
	return strings.TrimSpace(out), err
}

func (r *DeterministicLockfileResolver) runGitRaw(ctx context.Context, dir string, withAuth bool, args ...string) (string, error) {
	fullArgs := append([]string{"-c", "core.hooksPath=/dev/null", "-c", "gc.auto=0"}, args...)
	cmd := exec.CommandContext(ctx, defaultStr(r.GitBin, "git"), fullArgs...) //nolint:gosec // G204: invokes configured git binary with explicit argv (no shell)
	cmd.Dir = dir
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if withAuth && strings.TrimSpace(r.Token) != "" {
		basic := base64.StdEncoding.EncodeToString([]byte(defaultStr(r.GitAuthUsername, defaultGitAuthUsername) + ":" + strings.TrimSpace(r.Token)))
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+basic)
	}
	cmd.Env = env
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		if trimmed := strings.TrimSpace(buf.String()); trimmed != "" {
			return buf.String(), fmt.Errorf("%w: %s", err, trimmed)
		}
		return buf.String(), err
	}
	return buf.String(), nil
}

func defaultStr(v, fallback string) string {
	if s := strings.TrimSpace(v); s != "" {
		return s
	}
	return fallback
}

func safeJoinUnder(baseDir, relPath string) (string, error) {
	cleanBase := filepath.Clean(baseDir)
	full := filepath.Clean(filepath.Join(cleanBase, filepath.FromSlash(relPath)))
	rel, err := filepath.Rel(cleanBase, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("conflicted file path escapes worktree")
	}
	return full, nil
}

func splitRepoName(full string) (string, string, bool) {
	parts := strings.SplitN(strings.TrimSpace(full), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}
