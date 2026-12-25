// Package forge defines the forge provider port and shared DTOs for MergeRail.
package forge

import (
	"context"
	"errors"
	"strings"
	"time"
)

// SupportsVerifiedFastForward reports whether the configured forge type supports
// MergeRail's verified fast-forward Actions job verification and speculative trains.
func SupportsVerifiedFastForward(forgeType string) bool {
	switch strings.ToLower(strings.TrimSpace(forgeType)) {
	case "", TypeGitea, TypeForgejo:
		return true
	default:
		return false
	}
}

// ErrCommentCreateUnconfirmed means the Forge may have accepted the write.
var ErrCommentCreateUnconfirmed = errors.New("comment creation outcome is unconfirmed")

// IssueComment captures minimal metadata for a pull request or issue comment.
type IssueComment struct {
	ID     int64
	UserID int64
	Body   string
}

// StatusComments is an optional capability for updating a pull request's summary.
type StatusComments interface {
	ListIssueComments(ctx context.Context, owner, repo string, number int) ([]IssueComment, error)
	CreateStatusComment(ctx context.Context, owner, repo string, number int, body string) error
	EditIssueComment(ctx context.Context, owner, repo string, id int64, body string) error
}

// User represents an authenticated Gitea user or bot account.
type User struct {
	ID      int64
	Login   string
	IsAdmin bool
}

// Repository captures essential repository metadata.
type Repository struct {
	FullName                  string
	DefaultBranch             string
	DefaultMergeStyle         string
	DefaultDeleteBranch       bool
	AllowMergeCommits         bool
	AllowSquashMerge          bool
	AllowFastForwardOnlyMerge bool
	AllowManualMerge          bool
	AutodetectManualMerge     bool
	HasActions                bool
	Archived                  bool
	Private                   bool
	Mirror                    bool
	Description               string
	HTMLURL                   string
}

// RepoSettingsPatch updates supported repository merge settings via PATCH /repos/{owner}/{repo}.
type RepoSettingsPatch struct {
	AllowFastForwardOnlyMerge *bool
	AllowManualMerge          *bool
	AutodetectManualMerge     *bool
}

// Branch captures a branch's current head commit SHA.
type Branch struct {
	Name     string
	CommitID string
}

// Label represents a repository label.
type Label struct {
	ID    int64
	Name  string
	Color string
}

// PullRequest captures PR metadata needed by the merge queue.
type PullRequest struct {
	Number           int
	State            string
	Title            string
	Body             string
	Author           string
	Draft            bool
	Mergeable        bool
	Merged           bool
	MergeBase        string
	MergeCommitSHA   string
	BaseBranch       string
	BaseSHA          string
	BaseRepoFullName string
	HeadBranch       string
	HeadSHA          string
	HeadRepoFullName string
	HTMLURL          string
	Labels           []Label
}

// HasLabel returns true if the PR has the named label (case-insensitive).
func (pr PullRequest) HasLabel(name string) bool {
	for _, l := range pr.Labels {
		if equalFoldTrim(l.Name, name) {
			return true
		}
	}
	return false
}

// LabelNames returns all attached label names.
func (pr PullRequest) LabelNames() []string {
	out := make([]string, 0, len(pr.Labels))
	for _, l := range pr.Labels {
		out = append(out, l.Name)
	}
	return out
}

// BranchProtection captures relevant branch protection settings.
type BranchProtection struct {
	RuleName                string
	BranchName              string
	EnableStatusCheck       bool
	StatusCheckContexts     []string
	BlockOnOutdatedBranch   bool
	BlockAdminMergeOverride bool
	RequiredApprovals       int
}

// CommitStatus represents a single commit status check.
type CommitStatus struct {
	CreatorID   int64
	Context     string
	Status      string // pending, success, error, failure, warning
	Description string
	TargetURL   string
}

// CombinedStatus aggregates all commit statuses for a SHA.
type CombinedStatus struct {
	State      string
	TotalCount int
	Statuses   []CommitStatus
}

// ActionRun represents a Gitea Actions workflow run.
type ActionRun struct {
	PullNumbers []int
	ID          int64
	RunNumber   int64
	Path        string
	Event       string
	Status      string // queued, in_progress, completed, waiting
	Conclusion  string // success, failure, cancelled, skipped, timed_out, ""
	HeadBranch  string
	HeadSHA     string
	HTMLURL     string
}

// ActionJob represents a job returned by the Gitea Actions API.
type ActionJob struct {
	ID          int64
	Name        string
	Status      string
	Conclusion  string
	HTMLURL     string
	Labels      []string
	RunnerID    int64
	RunnerName  string
	CreatedAt   time.Time
	StartedAt   time.Time
	CompletedAt time.Time
}

// ActionJobDiagnostics is an optional forge capability for rerunning failed
// workflow jobs and fetching bounded, sanitized job log tails.
type ActionJobDiagnostics interface {
	RerunFailedActionJobs(ctx context.Context, owner, repo string, runID int64) error
	GetActionJobLog(ctx context.Context, owner, repo string, jobID int64) (string, error)
}

// ActionRunner captures metadata and live status for a Forge Actions runner.
type ActionRunner struct {
	ID           int64
	Name         string
	Scope        string
	Labels       []string
	Status       string
	Busy         bool
	Online       bool
	Ephemeral    bool
	Version      string
	LastOnline   time.Time
	ObservedOnly bool
}

// ActionQueuedJob captures a queued, in-progress, or recent Actions workflow job.
type ActionQueuedJob struct {
	ID           int64
	RepoFullName string
	RunID        int64
	Name         string
	Status       string
	Labels       []string
	RunnerID     int64
	RunnerName   string
	CreatedAt    time.Time
	StartedAt    time.Time
}

// RunnerInspector is an optional forge capability for inspecting live Actions runners
// and queued or in-progress workflow jobs.
type RunnerInspector interface {
	ListAdminRunners(ctx context.Context) ([]ActionRunner, error)
	ListOrgRunners(ctx context.Context, org string) ([]ActionRunner, error)
	ListRepoRunners(ctx context.Context, owner, repo string) ([]ActionRunner, error)
	ListAdminJobs(ctx context.Context, status string, limit int) ([]ActionQueuedJob, error)
	ListRepoJobs(ctx context.Context, owner, repo, status string, limit int) ([]ActionQueuedJob, error)
}

// CommentCommandSupport is an optional forge capability for checking collaborator
// permissions and reacting to pull request slash command comments.
type CommentCommandSupport interface {
	GetCollaboratorPermission(ctx context.Context, owner, repo, username string) (string, error)
	AddCommentReaction(ctx context.Context, owner, repo string, commentID int64, reaction string) error
}

// PullReviewInspector is an optional forge capability for listing pull request reviews.
type PullReviewInspector interface {
	ListPullReviews(ctx context.Context, owner, repo string, number int) ([]PullReview, error)
}

// PullFilesInspector is an optional forge capability for listing changed file paths on a pull request.
type PullFilesInspector interface {
	ListPullFiles(ctx context.Context, owner, repo string, number int) ([]string, error)
}

// MergeOptions specifies parameters for merging a pull request.
type MergeOptions struct {
	Method                 string
	HeadCommitID           string
	DeleteBranchAfterMerge bool
	Title                  string
	Message                string
}

// Client defines the forge provider port implemented by internal/forge/gitea.
type Client interface {
	GetCurrentUser(ctx context.Context) (User, error)
	ListAccessibleRepos(ctx context.Context) ([]Repository, error)
	GetRepo(ctx context.Context, owner, repo string) (Repository, error)
	GetBranch(ctx context.Context, owner, repo, branch string) (Branch, error)
	ListOpenPulls(ctx context.Context, owner, repo string) ([]PullRequest, error)
	GetPull(ctx context.Context, owner, repo string, number int) (PullRequest, error)
	UpdatePullBranch(ctx context.Context, owner, repo string, number int, style string) error
	MergePull(ctx context.Context, owner, repo string, number int, opts MergeOptions) (string, error)
	CreatePull(ctx context.Context, owner, repo, title, body, head, base string, labelIDs []int64) (PullRequest, error)
	ClosePull(ctx context.Context, owner, repo string, number int) error
	DeleteBranch(ctx context.Context, owner, repo, branch string) error
	MarkPullManuallyMerged(ctx context.Context, owner, repo string, number int, mergeCommitID string, deleteBranch bool) error
	UpdateRepoSettings(ctx context.Context, owner, repo string, patch RepoSettingsPatch) (Repository, error)
	ListBranchProtections(ctx context.Context, owner, repo string) ([]BranchProtection, error)
	GetCombinedStatus(ctx context.Context, owner, repo, sha string) (CombinedStatus, error)
	ListActionRuns(ctx context.Context, owner, repo string, limit int) ([]ActionRun, error)
	ListActionRunJobs(ctx context.Context, owner, repo string, runID int64) ([]ActionJob, error)
	CancelActionRun(ctx context.Context, owner, repo string, runID int64) error
	RerunActionRun(ctx context.Context, owner, repo string, runID int64) error
	ListUserReposWithToken(ctx context.Context, bearerToken string) ([]Repository, error)
	AddCollaboratorWithToken(ctx context.Context, bearerToken, owner, repo, collaborator, permission string) error
	ListLabels(ctx context.Context, owner, repo string) ([]Label, error)
	CreateLabel(ctx context.Context, owner, repo, name, color, description string) (Label, error)
	AddIssueLabels(ctx context.Context, owner, repo string, index int, labelIDs []int64) error
	RemoveIssueLabel(ctx context.Context, owner, repo string, index int, labelID int64) error
	CreateIssueComment(ctx context.Context, owner, repo string, index int, body string) error
	GetFileContent(ctx context.Context, owner, repo, filePath, ref string) ([]byte, bool, error)
}

func equalFoldTrim(a, b string) bool {
	if len(a) == len(b) && a == b {
		return true
	}
	return normalize(a) == normalize(b)
}

func normalize(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b = append(b, c)
	}
	return string(b)
}
