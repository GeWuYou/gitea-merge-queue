// Package gitops executes isolated Git workspace operations for speculative merge batches.
package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// GitCommandTimeout bounds each individual local git subprocess execution.
const GitCommandTimeout = 90 * time.Second

// BatchPRInput describes one candidate PR to merge into a speculative batch branch.
type BatchPRInput struct {
	PRNumber   int
	BaseBranch string
	HeadBranch string
	HeadSHA    string
	Title      string
}

// BuildBatchRequest specifies parameters for constructing a speculative batch branch.
type BuildBatchRequest struct {
	Owner                  string
	Repo                   string
	BaseBranch             string
	BaseRef                string // Optional remote ref holding BaseSHA (defaults to refs/heads/<BaseBranch>).
	BaseSHA                string
	BatchBranch            string
	SingleCandidate        bool   // Push a one-member candidate for serial or speculative-train verification.
	AllowBaseConflictDefer bool   // Defer even the first member on conflict (used when BaseSHA is an unmerged predecessor).
	CommitStyle            string // "merge" (default: git merge --no-ff) or "squash"
	AuthorName             string
	AuthorEmail            string
	Items                  []BatchPRInput
	// MessageFor optionally renders the commit subject and body for each included PR.
	MessageFor func(it BatchPRInput, commitStyle string) (title, body string)
	// BeforePush records the candidate identity before Git can change the remote.
	// If it fails, the builder must leave the remote untouched.
	BeforePush func(BuildBatchResult) error
}

// BuiltMember records a PR successfully merged into the batch branch.
type BuiltMember struct {
	PRNumber  int
	HeadSHA   string
	CommitSHA string
}

// ConflictedMember records a PR ejected locally during batch construction due to a direct conflict with base.
type ConflictedMember struct {
	PRNumber int
	HeadSHA  string
	Reason   string
}

// DeferredMember records a PR skipped out of the current batch because it conflicted with an unmerged
// earlier member or speculative predecessor (rather than directly against the target branch).
type DeferredMember struct {
	PRNumber int
	HeadSHA  string
	Reason   string
}

// BuildBatchResult captures the outcome of building and pushing a speculative batch branch.
type BuildBatchResult struct {
	BatchHeadSHA string
	Included     []BuiltMember
	Conflicted   []ConflictedMember
	Deferred     []DeferredMember
}

// Builder abstracts Git workspace operations for building speculative batch branches.
type Builder interface {
	BuildBatchBranch(ctx context.Context, req BuildBatchRequest) (BuildBatchResult, error)
	HasFirstParent(ctx context.Context, owner, repo, baseBranch, baseSHA string, pr BatchPRInput) (bool, error)
}

// CandidateBranchCleaner can delete an ephemeral ref only if it still has its recorded SHA.
type CandidateBranchCleaner interface {
	DeleteCandidateBranch(ctx context.Context, owner, repo, branch, sha string) error
}

// RepoCacheCleaner removes a repository's local git workspace cache directory.
type RepoCacheCleaner interface {
	RemoveRepoCache(owner, repo string) error
}

// ExecBuilder implements Builder using isolated per-repository git workspaces.
type ExecBuilder struct {
	baseDir         string
	remoteURL       func(owner, repo string) string
	token           string
	gitBin          string
	prRefFormat     string
	gitAuthUsername string
}

// NewExecBuilder creates a Builder pointing at a Forge HTTP(S) base URL.
func NewExecBuilder(cacheDir, forgeBaseURL, forgeToken string) *ExecBuilder {
	trimmed := normalizeGitBaseURL(forgeBaseURL)
	return &ExecBuilder{
		baseDir: strings.TrimSpace(cacheDir),
		remoteURL: func(owner, repo string) string {
			return fmt.Sprintf("%s/%s/%s.git", trimmed, owner, repo)
		},
		token:           strings.TrimSpace(forgeToken),
		gitBin:          "git",
		prRefFormat:     defaultPRRefFormat,
		gitAuthUsername: defaultGitAuthUsername,
	}
}

// NewLocalExecBuilder creates a Builder using a custom remote URL resolver (useful for local bare repo tests).
func NewLocalExecBuilder(cacheDir string, resolver func(owner, repo string) string) *ExecBuilder {
	return &ExecBuilder{
		baseDir:         strings.TrimSpace(cacheDir),
		remoteURL:       resolver,
		gitBin:          "git",
		prRefFormat:     defaultPRRefFormat,
		gitAuthUsername: defaultGitAuthUsername,
	}
}

var unsafeDirChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func sanitizeRepoDir(owner, repo string) string {
	o := unsafeDirChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(owner)), "_")
	r := unsafeDirChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(repo)), "_")
	return o + "__" + r
}

func resolveCommitMessage(req BuildBatchRequest, it BatchPRInput, style string) string {
	if req.MessageFor != nil {
		title, body := req.MessageFor(it, style)
		if msg := formatGitCommitMessage(title, body); msg != "" {
			return msg
		}
	}
	prTitle := strings.TrimSpace(it.Title)
	if prTitle == "" {
		prTitle = fmt.Sprintf("PR #%d", it.PRNumber)
	}
	if style == "squash" {
		return fmt.Sprintf("%s (#%d)", prTitle, it.PRNumber)
	}
	base := strings.TrimSpace(it.BaseBranch)
	if base == "" {
		base = strings.TrimSpace(req.BaseBranch)
	}
	head := strings.TrimSpace(it.HeadBranch)
	if head == "" {
		head = fmt.Sprintf("pr-%d", it.PRNumber)
	}
	return fmt.Sprintf("Merge pull request '%s' (#%d) from %s into %s", prTitle, it.PRNumber, head, base)
}

func formatGitCommitMessage(title, body string) string {
	t := strings.TrimSpace(title)
	b := strings.TrimSpace(body)
	if t == "" {
		return b
	}
	if b == "" {
		return t
	}
	return t + "\n\n" + b
}

// BuildBatchBranch fetches base + candidate PR refs, merges non-conflicting PRs onto a fresh batch branch,
// ejects conflicting PRs individually without aborting healthy members, and pushes the batch branch.
func (b *ExecBuilder) BuildBatchBranch(ctx context.Context, req BuildBatchRequest) (BuildBatchResult, error) {
	if len(req.Items) == 0 {
		return BuildBatchResult{}, errors.New("gitops: empty batch items")
	}
	if strings.TrimSpace(req.BaseBranch) == "" || strings.TrimSpace(req.BatchBranch) == "" {
		return BuildBatchResult{}, errors.New("gitops: base_branch and batch_branch are required")
	}
	repoDir, err := b.prepareRepo(ctx, req.Owner, req.Repo)
	if err != nil {
		return BuildBatchResult{}, err
	}
	if err := b.fetchExactRefs(ctx, repoDir, req.BaseBranch, req.BaseRef, req.BaseSHA, req.Items); err != nil {
		return BuildBatchResult{}, err
	}

	b.configureBatchAuthor(ctx, repoDir, req.AuthorName, req.AuthorEmail)

	if _, err := b.runGit(ctx, repoDir, false, "checkout", "-B", req.BatchBranch, req.BaseSHA); err != nil {
		return BuildBatchResult{}, fmt.Errorf("git checkout batch branch: %w", err)
	}

	var result BuildBatchResult
	style := strings.ToLower(strings.TrimSpace(req.CommitStyle))
	prevHead := strings.TrimSpace(req.BaseSHA)
	for _, it := range req.Items {
		if reason, ok := b.mergeBatchItem(ctx, repoDir, style, req, it); !ok {
			recordBatchConflict(&result, req.AllowBaseConflictDefer, it.PRNumber, it.HeadSHA, reason)
			continue
		}
		commitSHA, err := b.runGit(ctx, repoDir, false, "rev-parse", "HEAD")
		if err != nil {
			return BuildBatchResult{}, fmt.Errorf("rev-parse HEAD after PR #%d: %w", it.PRNumber, err)
		}
		commitSHA = strings.TrimSpace(commitSHA)
		if strings.EqualFold(commitSHA, prevHead) {
			recordBatchConflict(&result, req.AllowBaseConflictDefer, it.PRNumber, it.HeadSHA, "PR introduces no new commit over current batch head")
			continue
		}
		prevHead = commitSHA
		result.Included = append(result.Included, BuiltMember{
			PRNumber:  it.PRNumber,
			HeadSHA:   it.HeadSHA,
			CommitSHA: commitSHA,
		})
	}

	if len(result.Included) == 0 {
		return result, nil
	}

	headSHA, err := b.runGit(ctx, repoDir, false, "rev-parse", "HEAD")
	if err != nil {
		return BuildBatchResult{}, fmt.Errorf("rev-parse batch HEAD: %w", err)
	}
	result.BatchHeadSHA = strings.TrimSpace(headSHA)

	// Only push when >=2 PRs remain; caller may fall back to serial when 1 PR remains.
	if len(result.Included) >= 2 || (req.SingleCandidate && len(result.Included) == 1) {
		if err := b.pushBatchBranch(ctx, repoDir, req, result); err != nil {
			return BuildBatchResult{}, err
		}
	}
	return result, nil
}

func (b *ExecBuilder) configureBatchAuthor(ctx context.Context, repoDir, name, email string) {
	authorName := strings.TrimSpace(name)
	if authorName == "" {
		authorName = "Merge Queue Bot"
	}
	authorEmail := strings.TrimSpace(email)
	if authorEmail == "" {
		authorEmail = "merge-queue-bot@noreply.localhost"
	}
	_, _ = b.runGit(ctx, repoDir, false, "config", "user.name", authorName)
	_, _ = b.runGit(ctx, repoDir, false, "config", "user.email", authorEmail)
}

func recordBatchConflict(result *BuildBatchResult, allowBaseDefer bool, prNum int, headSHA, reason string) {
	if len(result.Included) == 0 && !allowBaseDefer {
		result.Conflicted = append(result.Conflicted, ConflictedMember{
			PRNumber: prNum,
			HeadSHA:  headSHA,
			Reason:   reason,
		})
		return
	}
	result.Deferred = append(result.Deferred, DeferredMember{
		PRNumber: prNum,
		HeadSHA:  headSHA,
		Reason:   reason,
	})
}

func (b *ExecBuilder) mergeBatchItem(ctx context.Context, repoDir, style string, req BuildBatchRequest, it BatchPRInput) (string, bool) {
	if style == "squash" {
		return b.squashMergeItem(ctx, repoDir, req, it)
	}
	msg := resolveCommitMessage(req, it, "merge")
	if out, mErr := b.runGit(ctx, repoDir, false, "merge", "--no-ff", "--no-edit", "--no-verify", "-m", msg, it.HeadSHA); mErr != nil {
		_, _ = b.runGit(ctx, repoDir, false, "merge", "--abort")
		_, _ = b.runGit(ctx, repoDir, false, "reset", "--hard", "HEAD")
		_, _ = b.runGit(ctx, repoDir, false, "clean", "-fd")
		return summarizeGitConflict(out, mErr), false
	}
	return "", true
}

func (b *ExecBuilder) squashMergeItem(ctx context.Context, repoDir string, req BuildBatchRequest, it BatchPRInput) (string, bool) {
	if out, mErr := b.runGit(ctx, repoDir, false, "merge", "--squash", it.HeadSHA); mErr != nil {
		_, _ = b.runGit(ctx, repoDir, false, "reset", "--hard", "HEAD")
		_, _ = b.runGit(ctx, repoDir, false, "clean", "-fd")
		return summarizeGitConflict(out, mErr), false
	}
	msg := resolveCommitMessage(req, it, "squash")
	args := []string{"commit", "--no-verify", "-m", msg}
	// If staged diff is empty (changes already on base/previous PR), create an empty
	// squash commit so MemberCommits[pr] never aliases a previous PR's or base's SHA.
	if _, diffErr := b.runGit(ctx, repoDir, false, "diff", "--cached", "--quiet"); diffErr == nil {
		args = []string{"commit", "--allow-empty", "--no-verify", "-m", msg}
	}
	if _, cErr := b.runGit(ctx, repoDir, false, args...); cErr != nil {
		_, _ = b.runGit(ctx, repoDir, false, "reset", "--hard", "HEAD")
		return fmt.Sprintf("squash commit failed: %v", cErr), false
	}
	return "", true
}

func (b *ExecBuilder) pushBatchBranch(ctx context.Context, repoDir string, req BuildBatchRequest, result BuildBatchResult) error {
	if req.BeforePush != nil {
		if err := req.BeforePush(result); err != nil {
			return fmt.Errorf("record candidate before push: %w", err)
		}
	}
	if _, err := b.runGit(ctx, repoDir, true, "push", "--force-with-lease=refs/heads/"+req.BatchBranch+":", "origin", fmt.Sprintf("HEAD:refs/heads/%s", req.BatchBranch)); err != nil {
		return fmt.Errorf("git push batch branch %s: %w", req.BatchBranch, err)
	}
	return nil
}

// HasFirstParent checks the exact PR history used by snapshot versioning.
func (b *ExecBuilder) HasFirstParent(ctx context.Context, owner, repo, baseBranch, baseSHA string, pr BatchPRInput) (bool, error) {
	dir, err := b.prepareRepo(ctx, owner, repo)
	if err != nil {
		return false, err
	}
	if err := b.fetchExactRefs(ctx, dir, baseBranch, "", baseSHA, []BatchPRInput{pr}); err != nil {
		return false, err
	}
	if strings.EqualFold(baseSHA, pr.HeadSHA) {
		return true, nil
	}
	// Exclude everything already reachable from the base. The first parent of
	// the oldest remaining commit identifies where the PR first-parent chain joins it.
	out, err := b.runGit(ctx, dir, false, "rev-list", "--first-parent", pr.HeadSHA, "^"+baseSHA)
	if err != nil || out == "" {
		return false, err
	}
	commits := strings.Fields(out)
	firstParents, err := b.runGit(ctx, dir, false, "rev-list", "--parents", "-n", "1", commits[len(commits)-1])
	if err != nil {
		return false, err
	}
	fields := strings.Fields(firstParents)
	return len(fields) > 1 && strings.EqualFold(fields[1], baseSHA), nil
}

// DeleteCandidateBranch deletes an ephemeral candidate branch only if it still points to sha.
func (b *ExecBuilder) DeleteCandidateBranch(ctx context.Context, owner, repo, branch, sha string) error {
	dir, err := b.prepareRepo(ctx, owner, repo)
	if err != nil {
		return err
	}
	ref := "refs/heads/" + branch
	_, err = b.runGit(ctx, dir, true, "push", "--force-with-lease="+ref+":"+sha, "origin", ":"+ref)
	return err
}

// RemoveRepoCache removes the isolated git workspace cache for owner/repo if present.
func (b *ExecBuilder) RemoveRepoCache(owner, repo string) error {
	if b.baseDir == "" || strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
		return nil
	}
	baseClean := filepath.Clean(b.baseDir)
	target := filepath.Join(baseClean, sanitizeRepoDir(owner, repo))
	if filepath.Dir(target) != baseClean || target == baseClean {
		return fmt.Errorf("gitops: refusing to remove cache path outside base dir")
	}
	return os.RemoveAll(target)
}

func (b *ExecBuilder) prepareRepo(ctx context.Context, owner, repo string) (string, error) {
	if b.baseDir == "" {
		return "", errors.New("gitops: cache directory not configured")
	}

	repoDir := filepath.Join(b.baseDir, sanitizeRepoDir(owner, repo))
	if err := os.MkdirAll(repoDir, 0o750); err != nil {
		return "", fmt.Errorf("create git cache dir: %w", err)
	}

	remote := b.remoteURL(owner, repo)
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); errors.Is(err, os.ErrNotExist) {
		if _, err := b.runGit(ctx, repoDir, false, "init", "--quiet"); err != nil {
			return "", fmt.Errorf("git init: %w", err)
		}
		if _, err := b.runGit(ctx, repoDir, false, "remote", "add", "origin", remote); err != nil {
			return "", fmt.Errorf("git remote add: %w", err)
		}
	} else {
		_, _ = b.runGit(ctx, repoDir, false, "merge", "--abort")
		_, _ = b.runGit(ctx, repoDir, false, "reset", "--hard")
		_, _ = b.runGit(ctx, repoDir, false, "clean", "-fdx")
		if _, err := b.runGit(ctx, repoDir, false, "remote", "set-url", "origin", remote); err != nil {
			_, _ = b.runGit(ctx, repoDir, false, "remote", "add", "origin", remote)
		}
	}

	return repoDir, nil
}

func (b *ExecBuilder) fetchExactRefs(ctx context.Context, dir, baseBranch, baseRef, baseSHA string, items []BatchPRInput) error {
	refSpecBase := strings.TrimSpace(baseRef)
	if refSpecBase == "" {
		refSpecBase = fmt.Sprintf("refs/heads/%s", baseBranch)
	}
	args := []string{"fetch", "--no-tags", "--prune", "origin",
		fmt.Sprintf("+%s:refs/mq/base", refSpecBase)}
	for _, it := range items {
		args = append(args, fmt.Sprintf("+%s:refs/mq/pr-%d", b.prRef(it.PRNumber), it.PRNumber))
	}
	if _, err := b.runGit(ctx, dir, true, args...); err != nil {
		return fmt.Errorf("git fetch candidate refs: %w", err)
	}
	verify := func(ref, expected string) error {
		actual, err := b.runGit(ctx, dir, false, "rev-parse", ref)
		if err != nil {
			return err
		}
		if expected == "" || !strings.EqualFold(actual, expected) {
			return fmt.Errorf("candidate ref %s moved before fetch", ref)
		}
		return nil
	}
	if err := verify("refs/mq/base", baseSHA); err != nil {
		return err
	}
	for _, it := range items {
		if err := verify(fmt.Sprintf("refs/mq/pr-%d", it.PRNumber), it.HeadSHA); err != nil {
			return err
		}
	}
	return nil
}

func (b *ExecBuilder) runGit(ctx context.Context, dir string, withAuth bool, args ...string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, GitCommandTimeout)
	defer cancel()

	fullArgs := append([]string{
		"-c", "core.hooksPath=/dev/null",
		"-c", "pack.windowMemory=32m",
		"-c", "pack.packSizeLimit=64m",
		"-c", "pack.threads=1",
		"-c", "gc.auto=0",
	}, args...)

	cmd := exec.CommandContext(runCtx, b.gitBin, fullArgs...) //nolint:gosec // G204: invokes configured git binary with explicit argv (no shell)
	cmd.Dir = dir
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if withAuth && b.token != "" {
		// Pass HTTP auth header via Git env config so the token never appears in argv or .git/config.
		env = append(env,
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0="+b.gitBasicAuthHeader(),
		)
	}
	cmd.Env = env

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	out := strings.TrimSpace(buf.String())
	if err != nil {
		if out != "" {
			return out, fmt.Errorf("%w: %s", err, truncateMsg(out, 280))
		}
		return out, err
	}
	return out, nil
}

func summarizeGitConflict(out string, err error) string {
	lines := strings.Split(out, "\n")
	var conflicts []string
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "CONFLICT") {
			conflicts = append(conflicts, ln)
		}
	}
	if len(conflicts) > 0 {
		return truncateMsg(strings.Join(conflicts, "; "), 240)
	}
	if out != "" {
		return truncateMsg(out, 240)
	}
	return fmt.Sprintf("merge conflict: %v", err)
}

func truncateMsg(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
