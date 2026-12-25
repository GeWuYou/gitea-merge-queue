package scheduler

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// CheckOutcome represents the evaluated CI verdict for an active head SHA.
type CheckOutcome string

// CheckOutcome values classify the evaluated CI status of a candidate commit.
const (
	ChecksPending CheckOutcome = "pending"
	ChecksPassed  CheckOutcome = "passed"
	ChecksFailed  CheckOutcome = "failed"
	ChecksMissing CheckOutcome = "missing"
)

// CheckEvaluation summarizes the dual-source CI check result.
type CheckEvaluation struct {
	Outcome            CheckOutcome
	Summary            string
	SummaryKey         string
	SummaryParams      map[string]string
	URL                string
	RunID              int64
	WaitingForRunner   bool
	QueueWaitSec       int
	ExecStartedAt      time.Time
	FailedJobs         []domain.FailedJobSummary
	EarlyFailFast      bool
	AwaitingAppearance bool
	EvidenceIncomplete bool
}

// EvaluateChecks verifies CI readiness using Branch Protection contexts, Commit Statuses,
// and Gitea Actions workflow runs, enforcing anti-false-green timeouts.
func EvaluateChecks(
	ctx context.Context,
	client forge.Client,
	owner, repo string,
	baseBranch, headSHA string,
	headObservedAt time.Time,
	eff domain.EffectivePolicy,
	now time.Time,
) (CheckEvaluation, error) {
	requiredContexts, err := resolveRequiredCheckContexts(ctx, client, owner, repo, baseBranch, eff)
	if err != nil {
		return CheckEvaluation{}, err
	}

	combined, err := client.GetCombinedStatus(ctx, owner, repo, headSHA)
	if err != nil {
		return CheckEvaluation{}, fmt.Errorf("get combined status: %w", err)
	}
	runs, actionsErr := listActionRunsCached(ctx, client, owner, repo, 30)
	if actionsErr != nil {
		// Actions may be disabled on some repos; commit statuses still apply.
		runs = nil
	}

	statusByCtx, _ := indexLatestCommitStatuses(combined.Statuses)
	// Filter Actions runs for this exact headSHA on pull_request events, keeping ONLY
	// the latest run per workflow path so a fresh re-run supersedes earlier cancelled/failed attempts.
	prRuns := latestPRRunsByWorkflow(runs, headSHA)

	// If explicit/branch-protection required contexts exist, verify every one of them strictly
	// without failing or blocking on optional/non-required workflows.
	if len(requiredContexts) > 0 {
		return evaluateRequiredContextChecks(requiredContexts, statusByCtx, prRuns, headObservedAt, eff, now), nil
	}
	// Fallback mode: fail-fast on any failing or cancelled latest Actions run for this SHA.
	if failEval, failed := findFailedActionRun(prRuns); failed {
		return failEval, nil
	}
	return evaluateFallbackChecks(statusByCtx, prRuns, headSHA, headObservedAt, actionsErr, eff, now), nil
}

func resolveRequiredCheckContexts(
	ctx context.Context,
	client forge.Client,
	owner, repo, baseBranch string,
	eff domain.EffectivePolicy,
) ([]string, error) {
	switch eff.RequiredChecksMode {
	case "branch_protection":
		bps, err := client.ListBranchProtections(ctx, owner, repo)
		if err != nil {
			return nil, fmt.Errorf("list branch protections: %w", err)
		}
		var required []string
		for _, bp := range bps {
			if !bp.EnableStatusCheck {
				continue
			}
			pattern := bp.RuleName
			if pattern == "" {
				pattern = bp.BranchName
			}
			if matchBranchRule(pattern, baseBranch) {
				required = append(required, bp.StatusCheckContexts...)
			}
		}
		return required, nil
	case "explicit":
		return append([]string(nil), eff.ExplicitRequiredChecks...), nil
	default:
		return nil, nil
	}
}

func indexLatestCommitStatuses(statuses []forge.CommitStatus) (map[string]forge.CommitStatus, string) {
	// Gitea returns newest first; keep first seen per context.
	statusByCtx := make(map[string]forge.CommitStatus)
	var firstFailURL string
	for _, st := range statuses {
		if _, exists := statusByCtx[st.Context]; !exists {
			statusByCtx[st.Context] = st
		}
		if isFailureStatus(st.Status) && firstFailURL == "" {
			firstFailURL = st.TargetURL
		}
	}
	return statusByCtx, firstFailURL
}

func findFailedActionRun(prRuns []forge.ActionRun) (CheckEvaluation, bool) {
	for _, r := range prRuns {
		if isFailedConclusion(r.Conclusion) {
			return CheckEvaluation{
				Outcome:    ChecksFailed,
				Summary:    fmt.Sprintf("Actions run #%d (%s) concluded with %s", r.RunNumber, r.Path, r.Conclusion),
				SummaryKey: "ci.actions_run_concluded",
				SummaryParams: map[string]string{
					"run":        strconv.FormatInt(r.RunNumber, 10),
					"path":       r.Path,
					"conclusion": r.Conclusion,
				},
				URL:   r.HTMLURL,
				RunID: r.ID,
			}, true
		}
	}
	return CheckEvaluation{}, false
}

func evaluateRequiredContextChecks(
	requiredContexts []string,
	statusByCtx map[string]forge.CommitStatus,
	prRuns []forge.ActionRun,
	headObservedAt time.Time,
	eff domain.EffectivePolicy,
	now time.Time,
) CheckEvaluation {
	var pending []string
	var missing []string
	var passURL string
	matchedStatuses := make([]forge.CommitStatus, 0, len(requiredContexts))
	for _, reqCtx := range requiredContexts {
		st, ok := findStatus(statusByCtx, reqCtx)
		if !ok {
			missing = append(missing, reqCtx)
			continue
		}
		matchedStatuses = append(matchedStatuses, st)
		if isFailureStatus(st.Status) {
			return CheckEvaluation{
				Outcome:    ChecksFailed,
				Summary:    fmt.Sprintf("Required check %q failed (%s)", reqCtx, st.Status),
				SummaryKey: "ci.required_check_failed",
				SummaryParams: map[string]string{
					"check":  reqCtx,
					"status": st.Status,
				},
				URL: st.TargetURL,
			}
		}
		if passURL == "" {
			passURL = st.TargetURL
		}
		if !strings.EqualFold(st.Status, "success") {
			pending = append(pending, fmt.Sprintf("%s=%s", reqCtx, st.Status))
		}
	}
	reqRuns := filterRequiredActionRuns(prRuns, requiredContexts, matchedStatuses)
	if failEval, failed := findFailedActionRun(reqRuns); failed {
		return failEval
	}
	if len(missing) > 0 {
		if now.Sub(headObservedAt) >= time.Duration(eff.CIAppearTimeoutSec)*time.Second {
			return CheckEvaluation{
				Outcome:    ChecksMissing,
				Summary:    fmt.Sprintf("Required checks did not appear within %ds: %s", eff.CIAppearTimeoutSec, strings.Join(missing, ", ")),
				SummaryKey: "ci.required_checks_missing",
				SummaryParams: map[string]string{
					"timeout": strconv.Itoa(eff.CIAppearTimeoutSec),
					"checks":  strings.Join(missing, ", "),
				},
			}
		}
		return CheckEvaluation{
			Outcome:    ChecksPending,
			Summary:    fmt.Sprintf("Waiting for required checks to start: %s", strings.Join(missing, ", ")),
			SummaryKey: "ci.waiting_required_checks",
			SummaryParams: map[string]string{
				"checks": strings.Join(missing, ", "),
			},
			AwaitingAppearance: true,
			URL:                passURL,
		}
	}
	if len(pending) > 0 {
		return CheckEvaluation{
			Outcome:    ChecksPending,
			Summary:    fmt.Sprintf("Checks in progress: %s", strings.Join(pending, ", ")),
			SummaryKey: "ci.checks_in_progress",
			SummaryParams: map[string]string{
				"checks": strings.Join(pending, ", "),
			},
			URL: passURL,
		}
	}
	// Ensure no required PR actions run is still actively running when required statuses appear green.
	for _, r := range reqRuns {
		if r.Status == "queued" || r.Status == "in_progress" || r.Status == "waiting" {
			return CheckEvaluation{
				Outcome:    ChecksPending,
				Summary:    fmt.Sprintf("Actions run #%d still %s", r.RunNumber, r.Status),
				SummaryKey: "ci.actions_run_still",
				SummaryParams: map[string]string{
					"run":    strconv.FormatInt(r.RunNumber, 10),
					"status": r.Status,
				},
				URL:   r.HTMLURL,
				RunID: r.ID,
			}
		}
	}
	return CheckEvaluation{
		Outcome:    ChecksPassed,
		Summary:    fmt.Sprintf("All %d required check(s) passed", len(requiredContexts)),
		SummaryKey: "ci.all_required_checks_passed",
		SummaryParams: map[string]string{
			"count": strconv.Itoa(len(requiredContexts)),
		},
		URL: passURL,
	}
}

func evaluateFallbackChecks(
	statusByCtx map[string]forge.CommitStatus,
	prRuns []forge.ActionRun,
	headSHA string,
	headObservedAt time.Time,
	actionsErr error,
	eff domain.EffectivePolicy,
	now time.Time,
) CheckEvaluation {
	// Fallback mode (no branch protection contexts configured or any_success mode):
	// require at least one check to exist, zero failures, and zero pending runs/statuses.
	ctxNames := make([]string, 0, len(statusByCtx))
	for ctxName := range statusByCtx {
		ctxNames = append(ctxNames, ctxName)
	}
	sort.Strings(ctxNames)
	for _, ctxName := range ctxNames {
		st := statusByCtx[ctxName]
		if isFailureStatus(st.Status) {
			return CheckEvaluation{
				Outcome:    ChecksFailed,
				Summary:    fmt.Sprintf("Check %q failed (%s)", ctxName, st.Status),
				SummaryKey: "ci.check_failed",
				SummaryParams: map[string]string{
					"check":  ctxName,
					"status": st.Status,
				},
				URL: st.TargetURL,
			}
		}
	}
	if len(statusByCtx) == 0 && len(prRuns) == 0 {
		if now.Sub(headObservedAt) >= time.Duration(eff.CIAppearTimeoutSec)*time.Second {
			return CheckEvaluation{
				Outcome:    ChecksMissing,
				Summary:    fmt.Sprintf("No CI checks or Actions runs appeared for %s within %ds", shortSHA(headSHA), eff.CIAppearTimeoutSec),
				SummaryKey: "ci.no_checks_appeared",
				SummaryParams: map[string]string{
					"sha":     shortSHA(headSHA),
					"timeout": strconv.Itoa(eff.CIAppearTimeoutSec),
				},
			}
		}
		return CheckEvaluation{
			Outcome:            ChecksPending,
			Summary:            "Waiting for CI checks to appear",
			SummaryKey:         "ci.waiting_checks_appear",
			AwaitingAppearance: true,
			EvidenceIncomplete: actionsErr != nil,
		}
	}
	for ctxName, st := range statusByCtx {
		if !strings.EqualFold(st.Status, "success") {
			return CheckEvaluation{
				Outcome:    ChecksPending,
				Summary:    fmt.Sprintf("Check %q is %s", ctxName, st.Status),
				SummaryKey: "ci.check_status",
				SummaryParams: map[string]string{
					"check":  ctxName,
					"status": st.Status,
				},
				URL: st.TargetURL,
			}
		}
	}
	eval, done, lastURL := evaluateFallbackActionRuns(prRuns)
	if done {
		return eval
	}
	if lastURL == "" {
		lastURL = firstNonEmptyStatusURL(statusByCtx)
	}
	return CheckEvaluation{
		Outcome:    ChecksPassed,
		Summary:    fmt.Sprintf("All checks passed (%d status, %d runs)", len(statusByCtx), len(prRuns)),
		SummaryKey: "ci.all_checks_passed",
		SummaryParams: map[string]string{
			"statuses": strconv.Itoa(len(statusByCtx)),
			"runs":     strconv.Itoa(len(prRuns)),
		},
		URL: lastURL,
	}
}

func evaluateFallbackActionRuns(prRuns []forge.ActionRun) (CheckEvaluation, bool, string) {
	var lastURL string
	for _, r := range prRuns {
		if r.HTMLURL != "" && lastURL == "" {
			lastURL = r.HTMLURL
		}
		if r.Status != "completed" {
			return CheckEvaluation{
				Outcome:    ChecksPending,
				Summary:    fmt.Sprintf("Actions run #%d is %s", r.RunNumber, r.Status),
				SummaryKey: "ci.actions_run_status",
				SummaryParams: map[string]string{
					"run":    strconv.FormatInt(r.RunNumber, 10),
					"status": r.Status,
				},
				URL:   r.HTMLURL,
				RunID: r.ID,
			}, true, lastURL
		}
		if !strings.EqualFold(r.Conclusion, "success") {
			return CheckEvaluation{
				Outcome:    ChecksFailed,
				Summary:    fmt.Sprintf("Actions run #%d concluded with %q", r.RunNumber, r.Conclusion),
				SummaryKey: "ci.actions_run_concluded_quoted",
				SummaryParams: map[string]string{
					"run":        strconv.FormatInt(r.RunNumber, 10),
					"conclusion": r.Conclusion,
				},
				URL:   r.HTMLURL,
				RunID: r.ID,
			}, true, lastURL
		}
	}
	return CheckEvaluation{}, false, lastURL
}

func firstNonEmptyStatusURL(statusByCtx map[string]forge.CommitStatus) string {
	for _, st := range statusByCtx {
		if st.TargetURL != "" {
			return st.TargetURL
		}
	}
	return ""
}

func matchBranchRule(pattern, branch string) bool {
	if pattern == "" || pattern == branch {
		return true
	}
	ok, err := path.Match(pattern, branch)
	return err == nil && ok
}

func findStatus(m map[string]forge.CommitStatus, pattern string) (forge.CommitStatus, bool) {
	if st, ok := m[pattern]; ok {
		return st, true
	}
	for k, st := range m {
		if ok, err := path.Match(pattern, k); err == nil && ok {
			return st, true
		}
	}
	return forge.CommitStatus{}, false
}

func isFailureStatus(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "failure", "error":
		return true
	default:
		return false
	}
}

func isFailedConclusion(c string) bool {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "failure", "timed_out", "cancelled", "action_required":
		return true
	default:
		return false
	}
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func workflowKey(r forge.ActionRun) string {
	p := strings.TrimSpace(r.Path)
	if idx := strings.Index(p, "@"); idx >= 0 {
		p = p[:idx]
	}
	p = strings.ToLower(strings.TrimSpace(p))
	if p == "" {
		return "run:" + strconv.FormatInt(r.ID, 10)
	}
	return p
}

// latestPRRunsByWorkflow filters pull_request runs for headSHA and keeps only the latest run
// (highest RunNumber, tie-breaking by highest ID) per workflow path.
func latestPRRunsByWorkflow(runs []forge.ActionRun, headSHA string) []forge.ActionRun {
	byWorkflow := make(map[string]forge.ActionRun)
	for _, r := range runs {
		if !strings.EqualFold(r.HeadSHA, headSHA) {
			continue
		}
		if r.Event != "" && r.Event != "pull_request" && r.Event != "pull_request_sync" {
			continue
		}
		key := workflowKey(r)
		cur, exists := byWorkflow[key]
		if !exists || r.RunNumber > cur.RunNumber || (r.RunNumber == cur.RunNumber && r.ID > cur.ID) {
			byWorkflow[key] = r
		}
	}
	out := make([]forge.ActionRun, 0, len(byWorkflow))
	for _, r := range byWorkflow {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RunNumber != out[j].RunNumber {
			return out[i].RunNumber > out[j].RunNumber
		}
		return out[i].ID > out[j].ID
	})
	return out
}
