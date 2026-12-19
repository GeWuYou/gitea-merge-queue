package gitops

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// BatchPRInput describes one candidate PR to merge into a speculative batch branch.
type BatchPRInput struct {
	PRNumber   int
	HeadBranch string
	HeadSHA    string
	Title      string
}

// BuildBatchRequest specifies parameters for constructing a speculative batch branch.
type BuildBatchRequest struct {
	Owner       string
	Repo        string
	BaseBranch  string
	BaseSHA     string
	BatchBranch string
	CommitStyle string // "merge" (default: git merge --no-ff) or "squash"
	AuthorName  string
	AuthorEmail string
	Items       []BatchPRInput
}

// BuiltMember records a PR successfully merged into the batch branch.
type BuiltMember struct {
	PRNumber  int
	HeadSHA   string
	CommitSHA string
}

// ConflictedMember records a PR ejected locally during batch construction due to a Git conflict.
type ConflictedMember struct {
	PRNumber int
	HeadSHA  string
	Reason   string
}

// BuildBatchResult captures the outcome of building and pushing a speculative batch branch.
type BuildBatchResult struct {
	BatchHeadSHA string
	Included     []BuiltMember
	Conflicted   []ConflictedMember
}

// Builder abstracts Git workspace operations for building speculative batch branches.
type Builder interface {
	BuildBatchBranch(ctx context.Context, req BuildBatchRequest) (BuildBatchResult, error)
}

// ExecBuilder implements Builder using isolated per-repository git workspaces.
type ExecBuilder struct {
	baseDir   string
	remoteURL func(owner, repo string) string
	token     string
	gitBin    string
}

// NewExecBuilder creates a Builder pointing at a Gitea HTTP(S) base URL.
func NewExecBuilder(cacheDir, giteaBaseURL, giteaToken string) *ExecBuilder {
	trimmed := strings.TrimRight(strings.TrimSpace(giteaBaseURL), "/")
	trimmed = strings.TrimSuffix(trimmed, "/api/v1")
	return &ExecBuilder{
		baseDir: strings.TrimSpace(cacheDir),
		remoteURL: func(owner, repo string) string {
			return fmt.Sprintf("%s/%s/%s.git", trimmed, owner, repo)
		},
		token:  strings.TrimSpace(giteaToken),
		gitBin: "git",
	}
}

// NewLocalExecBuilder creates a Builder using a custom remote URL resolver (useful for local bare repo tests).
func NewLocalExecBuilder(cacheDir string, resolver func(owner, repo string) string) *ExecBuilder {
	return &ExecBuilder{
		baseDir:   strings.TrimSpace(cacheDir),
		remoteURL: resolver,
		gitBin:    "git",
	}
}

var unsafeDirChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func sanitizeRepoDir(owner, repo string) string {
	o := unsafeDirChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(owner)), "_")
	r := unsafeDirChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(repo)), "_")
	return o + "__" + r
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
	if b.baseDir == "" {
		return BuildBatchResult{}, errors.New("gitops: cache directory not configured")
	}

	repoDir := filepath.Join(b.baseDir, sanitizeRepoDir(req.Owner, req.Repo))
	if err := os.MkdirAll(repoDir, 0o750); err != nil {
		return BuildBatchResult{}, fmt.Errorf("create git cache dir: %w", err)
	}

	remote := b.remoteURL(req.Owner, req.Repo)
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); errors.Is(err, os.ErrNotExist) {
		if _, err := b.runGit(ctx, repoDir, false, "init", "--quiet"); err != nil {
			return BuildBatchResult{}, fmt.Errorf("git init: %w", err)
		}
		if _, err := b.runGit(ctx, repoDir, false, "remote", "add", "origin", remote); err != nil {
			return BuildBatchResult{}, fmt.Errorf("git remote add: %w", err)
		}
	} else {
		_, _ = b.runGit(ctx, repoDir, false, "merge", "--abort")
		_, _ = b.runGit(ctx, repoDir, false, "reset", "--hard")
		_, _ = b.runGit(ctx, repoDir, false, "clean", "-fdx")
		if _, err := b.runGit(ctx, repoDir, false, "remote", "set-url", "origin", remote); err != nil {
			_, _ = b.runGit(ctx, repoDir, false, "remote", "add", "origin", remote)
		}
	}

	authorName := strings.TrimSpace(req.AuthorName)
	if authorName == "" {
		authorName = "Merge Queue Bot"
	}
	authorEmail := strings.TrimSpace(req.AuthorEmail)
	if authorEmail == "" {
		authorEmail = "merge-queue-bot@noreply.localhost"
	}
	_, _ = b.runGit(ctx, repoDir, false, "config", "user.name", authorName)
	_, _ = b.runGit(ctx, repoDir, false, "config", "user.email", authorEmail)

	// Fetch base branch and all candidate PR heads in one network round-trip.
	fetchArgs := []string{
		"fetch", "--no-tags", "--prune", "origin",
		fmt.Sprintf("+refs/heads/%s:refs/mq/base", req.BaseBranch),
	}
	for _, it := range req.Items {
		fetchArgs = append(fetchArgs, fmt.Sprintf("+refs/pull/%d/head:refs/mq/pr-%d", it.PRNumber, it.PRNumber))
	}
	if _, err := b.runGit(ctx, repoDir, true, fetchArgs...); err != nil {
		// Fallback for non-Gitea remotes without refs/pull/<N>/head: try head branch names.
		fallbackArgs := []string{
			"fetch", "--no-tags", "--prune", "origin",
			fmt.Sprintf("+refs/heads/%s:refs/mq/base", req.BaseBranch),
		}
		for _, it := range req.Items {
			if strings.TrimSpace(it.HeadBranch) != "" {
				fallbackArgs = append(fallbackArgs, fmt.Sprintf("+refs/heads/%s:refs/mq/pr-%d", it.HeadBranch, it.PRNumber))
			}
		}
		if _, fbErr := b.runGit(ctx, repoDir, true, fallbackArgs...); fbErr != nil {
			return BuildBatchResult{}, fmt.Errorf("git fetch batch refs: %w (fallback: %v)", err, fbErr)
		}
	}

	baseRef := "refs/mq/base"
	if strings.TrimSpace(req.BaseSHA) != "" {
		if _, err := b.runGit(ctx, repoDir, false, "cat-file", "-e", req.BaseSHA+"^{commit}"); err == nil {
			baseRef = req.BaseSHA
		}
	}
	if _, err := b.runGit(ctx, repoDir, false, "checkout", "-B", req.BatchBranch, baseRef); err != nil {
		return BuildBatchResult{}, fmt.Errorf("git checkout batch branch: %w", err)
	}

	var result BuildBatchResult
	style := strings.ToLower(strings.TrimSpace(req.CommitStyle))
	for _, it := range req.Items {
		prRef := fmt.Sprintf("refs/mq/pr-%d", it.PRNumber)
		resolvedSHA, err := b.runGit(ctx, repoDir, false, "rev-parse", prRef)
		if err != nil {
			result.Conflicted = append(result.Conflicted, ConflictedMember{
				PRNumber: it.PRNumber,
				HeadSHA:  it.HeadSHA,
				Reason:   fmt.Sprintf("unable to resolve PR #%d ref: %v", it.PRNumber, err),
			})
			continue
		}
		resolvedSHA = strings.TrimSpace(resolvedSHA)
		if it.HeadSHA != "" && !strings.EqualFold(resolvedSHA, it.HeadSHA) {
			// Head moved while fetching; prefer exact expected SHA if reachable.
			if _, catErr := b.runGit(ctx, repoDir, false, "cat-file", "-e", it.HeadSHA+"^{commit}"); catErr == nil {
				resolvedSHA = it.HeadSHA
			}
		}

		if style == "squash" {
			if out, mErr := b.runGit(ctx, repoDir, false, "merge", "--squash", resolvedSHA); mErr != nil {
				_, _ = b.runGit(ctx, repoDir, false, "reset", "--hard", "HEAD")
				_, _ = b.runGit(ctx, repoDir, false, "clean", "-fd")
				result.Conflicted = append(result.Conflicted, ConflictedMember{
					PRNumber: it.PRNumber,
					HeadSHA:  resolvedSHA,
					Reason:   summarizeGitConflict(out, mErr),
				})
				continue
			}
			// Check if anything is staged before committing (in case changes are already on base).
			if _, diffErr := b.runGit(ctx, repoDir, false, "diff", "--cached", "--quiet"); diffErr != nil {
				msg := fmt.Sprintf("%s (#%d)", strings.TrimSpace(it.Title), it.PRNumber)
				if strings.TrimSpace(it.Title) == "" {
					msg = fmt.Sprintf("Merge pull request #%d", it.PRNumber)
				}
				if _, cErr := b.runGit(ctx, repoDir, false, "commit", "--no-verify", "-m", msg); cErr != nil {
					_, _ = b.runGit(ctx, repoDir, false, "reset", "--hard", "HEAD")
					result.Conflicted = append(result.Conflicted, ConflictedMember{
						PRNumber: it.PRNumber,
						HeadSHA:  resolvedSHA,
						Reason:   fmt.Sprintf("squash commit failed: %v", cErr),
					})
					continue
				}
			}
		} else {
			msg := fmt.Sprintf("Merge pull request #%d into %s", it.PRNumber, req.BatchBranch)
			if strings.TrimSpace(it.Title) != "" {
				msg = fmt.Sprintf("Merge pull request #%d: %s", it.PRNumber, strings.TrimSpace(it.Title))
			}
			if out, mErr := b.runGit(ctx, repoDir, false, "merge", "--no-ff", "--no-edit", "--no-verify", "-m", msg, resolvedSHA); mErr != nil {
				_, _ = b.runGit(ctx, repoDir, false, "merge", "--abort")
				_, _ = b.runGit(ctx, repoDir, false, "reset", "--hard", "HEAD")
				_, _ = b.runGit(ctx, repoDir, false, "clean", "-fd")
				result.Conflicted = append(result.Conflicted, ConflictedMember{
					PRNumber: it.PRNumber,
					HeadSHA:  resolvedSHA,
					Reason:   summarizeGitConflict(out, mErr),
				})
				continue
			}
		}

		commitSHA, err := b.runGit(ctx, repoDir, false, "rev-parse", "HEAD")
		if err != nil {
			return BuildBatchResult{}, fmt.Errorf("rev-parse HEAD after PR #%d: %w", it.PRNumber, err)
		}
		result.Included = append(result.Included, BuiltMember{
			PRNumber:  it.PRNumber,
			HeadSHA:   resolvedSHA,
			CommitSHA: strings.TrimSpace(commitSHA),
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
	if len(result.Included) >= 2 {
		if _, err := b.runGit(ctx, repoDir, true, "push", "--force", "origin", fmt.Sprintf("HEAD:refs/heads/%s", req.BatchBranch)); err != nil {
			return BuildBatchResult{}, fmt.Errorf("git push batch branch %s: %w", req.BatchBranch, err)
		}
	}
	return result, nil
}

func (b *ExecBuilder) runGit(ctx context.Context, dir string, withAuth bool, args ...string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	fullArgs := append([]string{
		"-c", "core.hooksPath=/dev/null",
		"-c", "pack.windowMemory=32m",
		"-c", "pack.packSizeLimit=64m",
		"-c", "pack.threads=1",
		"-c", "gc.auto=0",
	}, args...)

	cmd := exec.CommandContext(runCtx, b.gitBin, fullArgs...)
	cmd.Dir = dir
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if withAuth && b.token != "" {
		// Pass HTTP auth header via Git env config so the token never appears in argv or .git/config.
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + b.token))
		env = append(env,
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: Basic "+basic,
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
