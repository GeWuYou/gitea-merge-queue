package domain

import "time"

// WebhookDeliveryFilter filters paginated inbound webhook delivery history queries.
type WebhookDeliveryFilter struct {
	Repo    string
	Event   string
	Outcome string
	Limit   int
	Offset  int
}

// FlakyJobStat summarizes flaky retry observations for one CI job within a window.
type FlakyJobStat struct {
	JobName       string    `json:"job_name"`
	RepoFullName  string    `json:"repo_full_name"`
	RetryCount    int       `json:"retry_count"`
	FailedCount   int       `json:"failed_count"`
	SuggestedGlob string    `json:"suggested_glob"`
	LastSeenAt    time.Time `json:"last_seen_at"`
}

// PolicyFieldProvenance explains which policy layer set an effective field value.
type PolicyFieldProvenance struct {
	Field  string `json:"field"`
	Value  any    `json:"value"`
	Source string `json:"source"` // "default" | "global" | "repo_file" | "repo_override" | "draft"
}

// PolicySimulationPR captures simulated eligibility and batch assignment for one open PR.
type PolicySimulationPR struct {
	PRNumber       int    `json:"pr_number"`
	Title          string `json:"title"`
	Author         string `json:"author"`
	BaseBranch     string `json:"base_branch"`
	Eligible       bool   `json:"eligible"`
	Reason         string `json:"reason,omitempty"`
	PriorityWeight int    `json:"priority_weight"`
	PriorityLabel  string `json:"priority_label,omitempty"`
	DependsOn      []int  `json:"depends_on,omitempty"`
	CycleDetected  bool   `json:"cycle_detected,omitempty"`
	Urgent         bool   `json:"urgent,omitempty"`
}

// PolicySimulationBatch previews how eligible PRs would be grouped into candidates.
type PolicySimulationBatch struct {
	BaseBranch    string        `json:"base_branch"`
	CandidateKind CandidateKind `json:"candidate_kind"`
	MemberPRs     []int         `json:"member_prs"`
}

// PolicySimulationResult holds the read-only dry-run output of POST /api/v1/policies/simulate.
type PolicySimulationResult struct {
	RepoFullName     string                  `json:"repo_full_name"`
	BaseBranch       string                  `json:"base_branch"`
	EffectivePolicy  EffectivePolicy         `json:"effective_policy"`
	Provenance       []PolicyFieldProvenance `json:"provenance"`
	OpenPRsEvaluated int                     `json:"open_prs_evaluated"`
	EligiblePRs      []PolicySimulationPR    `json:"eligible_prs"`
	RejectedPRs      []PolicySimulationPR    `json:"rejected_prs"`
	BatchPreview     []PolicySimulationBatch `json:"batch_preview"`
	FreezeActive     bool                    `json:"freeze_active"`
	FreezeWindowName string                  `json:"freeze_window_name,omitempty"`
}

// BackupFileInfo describes one SQLite backup archive stored on disk.
type BackupFileInfo struct {
	Name        string    `json:"name"`
	Kind        string    `json:"kind"` // "manual" | "pre_update" | "pre_restore" | "other"
	SizeBytes   int64     `json:"size_bytes"`
	ModifiedAt  time.Time `json:"modified_at"`
	AgeSec      int64     `json:"age_sec"`
	QuickCheck  string    `json:"quick_check"` // "ok" | "failed" | "skipped"
	CheckDetail string    `json:"check_detail,omitempty"`
}

// RepoHealthFactor contributes to an explainable 0-100 repository health score.
type RepoHealthFactor struct {
	Code    string `json:"code"`
	Delta   int    `json:"delta"`
	Summary string `json:"summary"`
}

// RepoHealthScore holds an explainable 0-100 operational health score for a repository.
type RepoHealthScore struct {
	Score   int                `json:"score"`
	Grade   string             `json:"grade"` // "A" | "B" | "C" | "D" | "F"
	Factors []RepoHealthFactor `json:"factors"`
}

// MatchAnyRepoPattern reports whether repo matches any glob in patterns.
// An empty patterns slice means unrestricted (all repos allowed).
func MatchAnyRepoPattern(patterns []string, repo string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, p := range patterns {
		if MatchRepoPattern(p, repo) {
			return true
		}
	}
	return false
}
