package scheduler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

type fakeForge struct {
	mu              sync.Mutex
	repos           map[string]forge.Repository
	branches        map[string]string // repo:branch -> sha
	pulls           map[string]*forge.PullRequest
	protections     map[string][]forge.BranchProtection
	statuses        map[string]forge.CombinedStatus // repo:sha -> status
	runListCalls    int
	runs            map[string][]forge.ActionRun // repo -> runs
	labels          map[string][]forge.Label
	comments        []string
	cancelledIDs    []int64
	rerunIDs        []int64
	updateCalls     []string
	mergeCalls      []string
	closedPulls     []int
	deletedBranches []string
	manuallyMerged  []string
	conflictPRs     map[string]bool
	headDriftPRs    map[string]bool
	onMergePull     func(owner, repo string, number int)
	mergeReplyError error
	runJobs         map[int64][]forge.ActionJob
	onReadRunJobs   func()
	nextSHA         int
	nextPRNum       int
}

func newFakeForge() *fakeForge {
	return &fakeForge{
		repos:        make(map[string]forge.Repository),
		branches:     make(map[string]string),
		pulls:        make(map[string]*forge.PullRequest),
		protections:  make(map[string][]forge.BranchProtection),
		statuses:     make(map[string]forge.CombinedStatus),
		runs:         make(map[string][]forge.ActionRun),
		labels:       make(map[string][]forge.Label),
		conflictPRs:  make(map[string]bool),
		headDriftPRs: make(map[string]bool),
		nextPRNum:    900,
	}
}

func (f *fakeForge) key(owner, repo string) string { return owner + "/" + repo }
func (f *fakeForge) prKey(owner, repo string, n int) string {
	return fmt.Sprintf("%s/%s#%d", owner, repo, n)
}

func (f *fakeForge) addRepo(fullName, baseSHA string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repos[fullName] = forge.Repository{
		FullName:                  fullName,
		DefaultBranch:             "main",
		DefaultMergeStyle:         "merge",
		DefaultDeleteBranch:       true,
		AllowMergeCommits:         true,
		AllowSquashMerge:          true,
		AllowFastForwardOnlyMerge: true,
		AllowManualMerge:          true,
		AutodetectManualMerge:     true,
		HasActions:                true,
	}
	f.branches[fullName+":main"] = baseSHA
	f.labels[fullName] = []forge.Label{
		{ID: 1, Name: "merge-queue"},
		{ID: 2, Name: "merge-queue:failed"},
		{ID: 3, Name: "priority/high"},
	}
}

func (f *fakeForge) addPR(fullName string, pr forge.PullRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := pr
	cp.Labels = append([]forge.Label(nil), pr.Labels...)
	if cp.State == "" {
		cp.State = "open"
	}
	if cp.BaseBranch == "" {
		cp.BaseBranch = "main"
	}
	f.pulls[fmt.Sprintf("%s#%d", fullName, pr.Number)] = &cp
}

func (f *fakeForge) setStatus(fullName, sha, ctxName, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses[fullName+":"+sha] = forge.CombinedStatus{
		State:      status,
		TotalCount: 1,
		Statuses: []forge.CommitStatus{{
			Context:   ctxName,
			Status:    status,
			TargetURL: "https://gitea.example/actions/runs/1",
		}},
	}
}

func (f *fakeForge) GetCurrentUser(context.Context) (forge.User, error) {
	return forge.User{ID: 99, Login: "merge-queue-bot"}, nil
}

func (f *fakeForge) ListAccessibleRepos(context.Context) ([]forge.Repository, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]forge.Repository, 0, len(f.repos))
	for _, r := range f.repos {
		out = append(out, r)
	}
	return out, nil
}

func (f *fakeForge) GetRepo(_ context.Context, owner, repo string) (forge.Repository, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.repos[f.key(owner, repo)]
	if !ok {
		return forge.Repository{}, domain.ErrNotFound
	}
	return r, nil
}

func (f *fakeForge) GetBranch(_ context.Context, owner, repo, branch string) (forge.Branch, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sha, exists := f.branches[f.key(owner, repo)+":"+branch]
	if !exists {
		return forge.Branch{}, domain.ErrNotFound
	}
	return forge.Branch{Name: branch, CommitID: sha}, nil
}

func (f *fakeForge) ListOpenPulls(_ context.Context, owner, repo string) ([]forge.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := f.key(owner, repo) + "#"
	out := make([]forge.PullRequest, 0)
	for k, pr := range f.pulls {
		if strings.HasPrefix(k, prefix) && pr.State == "open" {
			cp := *pr
			cp.Labels = append([]forge.Label(nil), pr.Labels...)
			out = append(out, cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out, nil
}

func (f *fakeForge) GetPull(_ context.Context, owner, repo string, number int) (forge.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pr, ok := f.pulls[f.prKey(owner, repo, number)]
	if !ok {
		return forge.PullRequest{}, domain.ErrNotFound
	}
	return *pr, nil
}

func (f *fakeForge) UpdatePullBranch(_ context.Context, owner, repo string, number int, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := f.prKey(owner, repo, number)
	f.updateCalls = append(f.updateCalls, k)
	if f.conflictPRs[k] {
		return fmt.Errorf("%w: conflict on file.go", domain.ErrMergeConflict)
	}
	pr := f.pulls[k]
	f.nextSHA++
	newHead := fmt.Sprintf("updated-%d-%d", number, f.nextSHA)
	pr.HeadSHA = newHead
	pr.MergeBase = f.branches[f.key(owner, repo)+":"+pr.BaseBranch]
	pr.Mergeable = true
	return nil
}

func (f *fakeForge) MergePull(_ context.Context, owner, repo string, number int, opts forge.MergeOptions) (string, error) {
	f.mu.Lock()
	k := f.prKey(owner, repo, number)
	f.mergeCalls = append(f.mergeCalls, k)
	if f.headDriftPRs[k] {
		delete(f.headDriftPRs, k)
		f.pulls[k].HeadSHA = "drifted-head-sha"
		f.mu.Unlock()
		return "", fmt.Errorf("%w: head commit mismatch", domain.ErrHeadDrift)
	}
	pr := f.pulls[k]
	if opts.HeadCommitID != "" && pr.HeadSHA != opts.HeadCommitID {
		actual := pr.HeadSHA
		f.mu.Unlock()
		return "", fmt.Errorf("%w: expected %s got %s", domain.ErrHeadDrift, opts.HeadCommitID, actual)
	}
	f.nextSHA++
	mergeSHA := fmt.Sprintf("main-merge-%d-%d", number, f.nextSHA)
	if opts.Method == verifiedMergeMethod {
		mergeSHA = opts.HeadCommitID
	}
	pr.Merged = true
	pr.State = "closed"
	pr.MergeCommitSHA = mergeSHA
	f.branches[f.key(owner, repo)+":"+pr.BaseBranch] = mergeSHA
	hook := f.onMergePull
	mergeErr := f.mergeReplyError
	f.mu.Unlock()
	if hook != nil {
		hook(owner, repo, number)
	}
	return mergeSHA, mergeErr
}

func (f *fakeForge) ListBranchProtections(_ context.Context, owner, repo string) ([]forge.BranchProtection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.protections[f.key(owner, repo)], nil
}

func (f *fakeForge) GetCombinedStatus(_ context.Context, owner, repo, sha string) (forge.CombinedStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.statuses[f.key(owner, repo)+":"+sha], nil
}

func (f *fakeForge) ListActionRuns(_ context.Context, owner, repo string, _ int) ([]forge.ActionRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runListCalls++
	return append([]forge.ActionRun(nil), f.runs[f.key(owner, repo)]...), nil
}

func (f *fakeForge) ListActionRunJobs(_ context.Context, _, _ string, runID int64) ([]forge.ActionJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onReadRunJobs != nil {
		f.onReadRunJobs()
	}
	return f.runJobs[runID], nil
}

func (f *fakeForge) CancelActionRun(_ context.Context, _ string, _ string, runID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelledIDs = append(f.cancelledIDs, runID)
	return nil
}

func (f *fakeForge) RerunActionRun(_ context.Context, _ string, _ string, runID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rerunIDs = append(f.rerunIDs, runID)
	return nil
}

func (f *fakeForge) ListUserReposWithToken(ctx context.Context, _ string) ([]forge.Repository, error) {
	return f.ListAccessibleRepos(ctx)
}

func (f *fakeForge) AddCollaboratorWithToken(_ context.Context, _, _, _, _, _ string) error {
	return nil
}

func (f *fakeForge) ListLabels(_ context.Context, owner, repo string) ([]forge.Label, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]forge.Label(nil), f.labels[f.key(owner, repo)]...), nil
}

func (f *fakeForge) CreateLabel(_ context.Context, owner, repo, name, color, _ string) (forge.Label, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	lbl := forge.Label{ID: int64(len(f.labels[f.key(owner, repo)]) + 10), Name: name, Color: color}
	f.labels[f.key(owner, repo)] = append(f.labels[f.key(owner, repo)], lbl)
	return lbl, nil
}

func (f *fakeForge) AddIssueLabels(_ context.Context, owner, repo string, index int, labelIDs []int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	pr := f.pulls[f.prKey(owner, repo, index)]
	if pr == nil {
		return nil
	}
	for _, id := range labelIDs {
		for _, l := range f.labels[f.key(owner, repo)] {
			if l.ID == id {
				pr.Labels = append(pr.Labels, l)
			}
		}
	}
	return nil
}

func (f *fakeForge) RemoveIssueLabel(_ context.Context, owner, repo string, index int, labelID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	pr := f.pulls[f.prKey(owner, repo, index)]
	if pr == nil {
		return nil
	}
	kept := make([]forge.Label, 0, len(pr.Labels))
	for _, l := range pr.Labels {
		if l.ID != labelID {
			kept = append(kept, l)
		}
	}
	pr.Labels = kept
	return nil
}

func (f *fakeForge) CreateIssueComment(_ context.Context, _ string, _ string, _ int, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, body)
	return nil
}

func (f *fakeForge) GetFileContent(_ context.Context, _, _, _, _ string) ([]byte, bool, error) {
	return nil, false, nil
}

func (f *fakeForge) CreatePull(_ context.Context, owner, repo, title, body, head, base string, labelIDs []int64) (forge.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextPRNum++
	num := f.nextPRNum
	fullName := f.key(owner, repo)
	var attached []forge.Label
	for _, id := range labelIDs {
		for _, l := range f.labels[fullName] {
			if l.ID == id {
				attached = append(attached, l)
			}
		}
	}
	headSHA := f.branches[fullName+":"+head]
	if headSHA == "" {
		headSHA = fmt.Sprintf("batch-head-%d", num)
	}
	pr := forge.PullRequest{
		Number:           num,
		State:            "open",
		Title:            title,
		Body:             body,
		BaseBranch:       base,
		HeadBranch:       head,
		HeadRepoFullName: fullName,
		HeadSHA:          headSHA,
		MergeBase:        f.branches[fullName+":"+base],
		Mergeable:        true,
		HTMLURL:          fmt.Sprintf("https://gitea.example/%s/pulls/%d", fullName, num),
		Labels:           attached,
	}
	cp := pr
	f.pulls[f.prKey(owner, repo, num)] = &cp
	return pr, nil
}

func (f *fakeForge) ClosePull(_ context.Context, owner, repo string, number int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closedPulls = append(f.closedPulls, number)
	if pr, ok := f.pulls[f.prKey(owner, repo, number)]; ok {
		pr.State = "closed"
	}
	return nil
}

func (f *fakeForge) DeleteBranch(_ context.Context, owner, repo, branch string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedBranches = append(f.deletedBranches, branch)
	delete(f.branches, f.key(owner, repo)+":"+branch)
	return nil
}

func (f *fakeForge) MarkPullManuallyMerged(_ context.Context, owner, repo string, number int, mergeCommitID string, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := f.prKey(owner, repo, number)
	f.manuallyMerged = append(f.manuallyMerged, k)
	if pr, ok := f.pulls[k]; ok {
		pr.Merged = true
		pr.State = "closed"
		pr.MergeCommitSHA = mergeCommitID
	}
	return nil
}

func (f *fakeForge) UpdateRepoSettings(_ context.Context, owner, repo string, patch forge.RepoSettingsPatch) (forge.Repository, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := f.key(owner, repo)
	r, ok := f.repos[k]
	if !ok {
		return forge.Repository{}, domain.ErrNotFound
	}
	if patch.AllowFastForwardOnlyMerge != nil {
		r.AllowFastForwardOnlyMerge = *patch.AllowFastForwardOnlyMerge
	}
	if patch.AllowManualMerge != nil {
		r.AllowManualMerge = *patch.AllowManualMerge
	}
	if patch.AutodetectManualMerge != nil {
		r.AutodetectManualMerge = *patch.AutodetectManualMerge
	}
	f.repos[k] = r
	return r, nil
}

func newTestHarness(t *testing.T, gp domain.GlobalPolicy, pools []domain.RunnerPool) (*Engine, *fakeForge, *policy.Manager, *sqlite.Store) {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mq.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ff := newFakeForge()
	pm, err := policy.NewManager(ctx, st, ff, &config.BootstrapPolicy{Global: gp, Pools: pools})
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := NewEngine(st, ff, pm, nil, logger)
	eng.cancelPollDelays = []time.Duration{0}
	return eng, ff, pm, st
}

func TestScenario1_ThreePRDominoSerialMerge(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.CancelSupersededMainCI = false
	eng, ff, _, _ := newTestHarness(t, gp, nil)

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	ff.protections["gewuyou/CoreGrid"] = []forge.BranchProtection{{
		RuleName:            "main",
		EnableStatusCheck:   true,
		StatusCheckContexts: []string{"CI / verify"},
	}}
	qLabel := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, Title: "PR 1", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: qLabel})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, Title: "PR 2", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: qLabel})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 3, Title: "PR 3", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true, Labels: qLabel})
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI / verify", "success")

	ctx := context.Background()
	// Reconcile 1: PR1 is already up-to-date and green -> merges without calling /update, then PR2 promotes and updates!
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	if !ff.pulls["gewuyou/CoreGrid#1"].Merged {
		t.Fatal("expected PR #1 merged")
	}
	if len(ff.updateCalls) != 1 || ff.updateCalls[0] != "gewuyou/CoreGrid#2" {
		t.Fatalf("expected only PR #2 updated (PR #1 skipped update), got %v", ff.updateCalls)
	}

	// Mark updated PR2 green and reconcile -> PR2 merges, PR3 updates!
	ff.setStatus("gewuyou/CoreGrid", ff.pulls["gewuyou/CoreGrid#2"].HeadSHA, "CI / verify", "success")
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	if !ff.pulls["gewuyou/CoreGrid#2"].Merged {
		t.Fatal("expected PR #2 merged")
	}

	// Mark updated PR3 green and reconcile -> PR3 merges!
	ff.setStatus("gewuyou/CoreGrid", ff.pulls["gewuyou/CoreGrid#3"].HeadSHA, "CI / verify", "success")
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	if !ff.pulls["gewuyou/CoreGrid#3"].Merged {
		t.Fatal("expected PR #3 merged")
	}
}

func TestScenario2_PriorityNonPreemptive(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, st := newTestHarness(t, gp, nil)

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 10, Title: "Normal Head", HeadSHA: "h10", MergeBase: "main-0", Mergeable: true, Labels: []forge.Label{{ID: 1, Name: "merge-queue"}}})
	ff.setStatus("gewuyou/CoreGrid", "h10", "CI / verify", "pending")

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")

	// Add normal #11 and high-priority #12 while #10 is active in WAITING_CI.
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 11, Title: "Normal Wait", HeadSHA: "h11", MergeBase: "main-0", Mergeable: true, Labels: []forge.Label{{ID: 1, Name: "merge-queue"}}})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 12, Title: "Urgent Wait", HeadSHA: "h12", MergeBase: "main-0", Mergeable: true, Labels: []forge.Label{{ID: 1, Name: "merge-queue"}, {ID: 3, Name: "priority/high"}}})
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")

	// #10 must NOT be preempted.
	it10, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 10)
	if it10 == nil || it10.State != domain.StateWaitingCI {
		t.Fatalf("expected #10 to stay WAITING_CI, got %+v", it10)
	}

	// Finish #10 -> #12 (priority/high) must be promoted ahead of #11!
	ff.setStatus("gewuyou/CoreGrid", "h10", "CI / verify", "success")
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	it12, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 12)
	if it12 == nil || !it12.State.IsActive() {
		t.Fatalf("expected #12 promoted ahead of #11, got %+v", it12)
	}
}

func TestScenario3_DependsOnOrdering(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, st := newTestHarness(t, gp, nil)

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, Title: "Child", Body: "Depends-On: #1", HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, Title: "Parent", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "pending")

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	it2, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 2)
	if it2 == nil || it2.State != domain.StateWaitingDep {
		t.Fatalf("expected #2 WAITING_DEP, got %+v", it2)
	}

	// Merge #1 -> #2 automatically transitions to queued and activates!
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "success")
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	it2, _ = st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 2)
	if it2 == nil || !it2.State.IsActive() {
		t.Fatalf("expected #2 active after #1 merged, got %+v", it2)
	}
}

func TestScenario4_ConflictEjectsAndPromotesNext(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, st := newTestHarness(t, gp, nil)

	ff.addRepo("gewuyou/CoreGrid", "main-1")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-1", Mergeable: true, Labels: q})
	ff.conflictPRs["gewuyou/CoreGrid#1"] = true
	ff.setStatus("gewuyou/CoreGrid", "h2", "CI", "pending")

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")

	// PR #1 should be ejected (no longer open in queue, label removed, comment posted), PR #2 promoted!
	if it1, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 1); it1 != nil {
		t.Fatalf("expected #1 ejected, still open: %+v", it1)
	}
	if ff.pulls["gewuyou/CoreGrid#1"].HasLabel("merge-queue") {
		t.Fatal("expected merge-queue label removed from conflicted PR #1")
	}
	if len(ff.comments) == 0 {
		t.Fatal("expected conflict eject comment")
	}
	if it2, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 2); it2 == nil || !it2.State.IsActive() {
		t.Fatalf("expected PR #2 immediately promoted, got %+v", it2)
	}
}

func TestScenario5_CIFailureAndAntiFalseGreenMissingTimeout(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.CIAppearTimeoutSec = 60
	eng, ff, _, st := newTestHarness(t, gp, nil)

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "failure")

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	// PR #1 failed CI -> ejected immediately; PR #2 has no checks yet -> stays pending.
	if it1, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 1); it1 != nil {
		t.Fatalf("expected #1 ejected on CI failure")
	}
	if it2, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 2); it2 == nil || it2.State != domain.StateWaitingCI {
		t.Fatalf("expected #2 waiting for CI to appear, got %+v", it2)
	} else if observed := it2.CIObservation; observed.Reason != "checks_not_seen" || observed.HeadSHA != "h2" || !observed.ObservedAt.Equal(now) {
		t.Fatalf("expected missing CI evidence for #2's checked head, got %+v", observed)
	}
	failed, err := st.GetQueueDiagnosticSnapshot(ctx, "gewuyou/CoreGrid", 1, "", false)
	if err != nil || failed == nil || failed.Item.CIObservation.Reason != "ci_failed" || failed.Item.CIObservation.HeadSHA != "h1" {
		t.Fatalf("failed CI evidence was not preserved: %+v, %v", failed, err)
	}

	// Advance clock past CIAppearTimeoutSec -> anti-false-green ejects #2 instead of merging!
	now = now.Add(65 * time.Second)
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	if ff.pulls["gewuyou/CoreGrid#2"].Merged {
		t.Fatal("PR #2 must NOT merge when zero checks appeared")
	}
	if it2, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 2); it2 != nil {
		t.Fatalf("expected #2 ejected after missing CI timeout, got %+v", it2)
	}
}

func TestQueueDiagnosticTerminalEventBelongsToItsAttempt(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, st := newTestHarness(t, gp, nil)
	now := time.Now().UTC().Add(-time.Minute)
	eng.now = func() time.Time { return now }

	const fullName = "acme/app"
	ff.addRepo(fullName, "base")
	ff.addPR(fullName, forge.PullRequest{
		Number: 1, HeadSHA: "head", MergeBase: "base", Mergeable: true,
		Labels: []forge.Label{{ID: 1, Name: "merge-queue"}},
	})
	ff.setStatus(fullName, "head", "CI", "failure")
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	failed, err := st.GetQueueDiagnosticSnapshot(ctx, fullName, 1, "", false)
	if err != nil || failed == nil || failed.Item.State != domain.StateEjected || len(failed.Events) == 0 {
		t.Fatalf("terminal attempt was missing its transition event: %+v, %v", failed, err)
	}
	final := failed.Events[0]
	if final.Kind != "ejected" || !final.CreatedAt.Equal(failed.Item.CompletedAt) {
		t.Fatalf("terminal event does not share the completion boundary: %+v", final)
	}

	now = now.Add(time.Second)
	ff.setStatus(fullName, "head", "CI", "pending")
	if err := eng.ManualRetry(ctx, "acme", "app", 1); err != nil {
		t.Fatal(err)
	}
	if err := eng.ReconcileRepo(ctx, "acme", "app"); err != nil {
		t.Fatal(err)
	}
	retried, err := st.GetQueueDiagnosticSnapshot(ctx, fullName, 1, "", false)
	if err != nil || retried == nil || retried.Item.ID == failed.Item.ID || retried.Item.State != domain.StateWaitingCI || len(retried.Events) == 0 {
		t.Fatalf("retry was missing its own transition events: %+v, %v", retried, err)
	}
	for _, event := range retried.Events {
		if event.Kind == "ejected" {
			t.Fatalf("retry included a previous attempt's event: %+v", event)
		}
	}
	past, err := st.GetQueueDiagnosticSnapshot(ctx, fullName, 1, failed.Item.ID, false)
	if err != nil || past == nil || len(past.Events) != len(failed.Events) || !reflect.DeepEqual(past.Events[0], final) {
		t.Fatalf("history changed after retry: %+v, %v", past, err)
	}
}

func TestScenario6_AuthorPushReverifyAndOptimisticLockDrift(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.MaxActivePushRetries = 1
	eng, ff, _, st := newTestHarness(t, gp, nil)

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "pending")

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")

	// Author pushes new commit h1-b -> reverifies (retry 1/1).
	ff.pulls["gewuyou/CoreGrid#1"].HeadSHA = "h1-b"
	ff.setStatus("gewuyou/CoreGrid", "h1-b", "CI", "success")
	// Simulate race during merge API call (optimistic head_commit_id drift).
	ff.headDriftPRs["gewuyou/CoreGrid#1"] = true
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	if ff.pulls["gewuyou/CoreGrid#1"].Merged {
		t.Fatal("PR #1 must not merge when head_commit_id drifted")
	}
	it1, _ := st.GetOpenQueueItem(ctx, "gewuyou/CoreGrid", 1)
	if it1 == nil || it1.State != domain.StateWaitingCI || it1.HeadSHA != "drifted-head-sha" {
		t.Fatalf("expected #1 back in WAITING_CI with drifted SHA, got %+v", it1)
	}
}

func TestScenario7_ExternalMainAdvanceTriggersResync(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, _ := newTestHarness(t, gp, nil)

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: []forge.Label{{ID: 1, Name: "merge-queue"}}})
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "pending")

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")

	// Someone pushes externally to main while PR #1 is in WAITING_CI.
	ff.branches["gewuyou/CoreGrid:main"] = "main-external-1"
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "success")
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")

	if ff.pulls["gewuyou/CoreGrid#1"].Merged {
		t.Fatal("must not merge PR #1 when base branch advanced externally")
	}
	if len(ff.updateCalls) != 1 {
		t.Fatalf("expected resync /update call, got %v", ff.updateCalls)
	}
}

func TestScenario8_CrossRepoRunnerPoolThrottlingAndDynamicResize(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	pools := []domain.RunnerPool{{
		Name:         "gewuyou-ci",
		MaxActive:    1,
		Enabled:      true,
		RepoPatterns: []string{"gewuyou/CoreGrid", "gewuyou/NeonFrontline"},
	}}
	eng, ff, pm, st := newTestHarness(t, gp, pools)

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	ff.addRepo("gewuyou/NeonFrontline", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "cg1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/NeonFrontline", forge.PullRequest{Number: 1, HeadSHA: "nf1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("gewuyou/CoreGrid", "cg1", "CI", "pending")
	ff.setStatus("gewuyou/NeonFrontline", "nf1", "CI", "pending")

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	_ = eng.ReconcileRepo(ctx, "gewuyou", "NeonFrontline")

	// Pool max_active=1 -> CoreGrid active, NeonFrontline MUST stay QUEUED!
	nfItem, _ := st.GetOpenQueueItem(ctx, "gewuyou/NeonFrontline", 1)
	if nfItem == nil || nfItem.State != domain.StateQueued {
		t.Fatalf("expected NeonFrontline throttled in QUEUED, got %+v", nfItem)
	}

	// Hot-reload pool max_active -> 2 without restart -> NeonFrontline immediately promotes!
	_, err := pm.UpsertPool(ctx, domain.RunnerPool{
		Name:         "gewuyou-ci",
		MaxActive:    2,
		Enabled:      true,
		RepoPatterns: []string{"gewuyou/CoreGrid", "gewuyou/NeonFrontline"},
	})
	if err != nil {
		t.Fatalf("resize pool: %v", err)
	}
	_ = eng.ReconcileRepo(ctx, "gewuyou", "NeonFrontline")
	nfItem, _ = st.GetOpenQueueItem(ctx, "gewuyou/NeonFrontline", 1)
	if nfItem == nil || !nfItem.State.IsActive() {
		t.Fatalf("expected NeonFrontline active after pool resize to 2, got %+v", nfItem)
	}

	// Lowering the limit must retain the two active heads while blocking new work.
	if _, err := pm.UpsertPool(ctx, domain.RunnerPool{
		Name: "gewuyou-ci", MaxActive: 1, Enabled: true, RepoPatterns: []string{"gewuyou/*"},
	}); err != nil {
		t.Fatal(err)
	}
	ff.addRepo("gewuyou/Third", "main-0")
	ff.addPR("gewuyou/Third", forge.PullRequest{Number: 1, HeadSHA: "third-1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("gewuyou/Third", "third-1", "CI", "pending")
	if err := eng.ReconcileRepo(ctx, "gewuyou", "Third"); err != nil {
		t.Fatal(err)
	}
	allOpen, err := st.ListOpenQueueItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if slots := CountPoolActive(allOpen, nil, pm.ResolvePool("gewuyou/Third"), pm.ResolvePool); slots != 2 {
		t.Fatalf("lowering the limit changed in-flight occupancy: %d", slots)
	}
	third, err := st.GetOpenQueueItem(ctx, "gewuyou/Third", 1)
	if err != nil || third == nil || third.State != domain.StateQueued {
		t.Fatalf("new repository was not held after lowering the limit: %+v, %v", third, err)
	}
}

func TestScenario9_CancelSupersededMainCIOnlyWhenQueueHasMorePRs(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.CancelSupersededMainCI = true
	gp.SupersededMainWorkflow = []string{"ci.yml"}
	eng, ff, _, _ := newTestHarness(t, gp, nil)

	ff.addRepo("gewuyou/CoreGrid", "main-0")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 2, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true, Labels: q})
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "success")

	// Pre-seed run matching the merge SHA that PR #1 will produce ("main-merge-1-1").
	ff.runs["gewuyou/CoreGrid"] = []forge.ActionRun{
		{ID: 501, RunNumber: 10, Path: "ci.yml@refs/heads/main", Event: "push", HeadBranch: "main", HeadSHA: "main-merge-1-1", Status: "queued"},
		{ID: 502, RunNumber: 11, Path: "mirror-github.yml@refs/heads/main", Event: "push", HeadBranch: "main", HeadSHA: "main-merge-1-1", Status: "queued"},
	}

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	// Give async cancellation goroutine a moment (delay=0 in test).
	time.Sleep(50 * time.Millisecond)

	ff.mu.Lock()
	cancelled := append([]int64(nil), ff.cancelledIDs...)
	ff.mu.Unlock()
	if len(cancelled) != 1 || cancelled[0] != 501 {
		t.Fatalf("expected only ci.yml run 501 cancelled (never mirror-github.yml 502), got %v", cancelled)
	}

	// Now merge the FINAL PR #2 -> its main push CI must NOT be cancelled!
	ff.setStatus("gewuyou/CoreGrid", ff.pulls["gewuyou/CoreGrid#2"].HeadSHA, "CI", "success")
	ff.mu.Lock()
	ff.runs["gewuyou/CoreGrid"] = append(ff.runs["gewuyou/CoreGrid"], forge.ActionRun{
		ID: 601, RunNumber: 12, Path: "ci.yml@refs/heads/main", Event: "push", HeadBranch: "main", HeadSHA: "main-merge-2-3", Status: "queued",
	})
	ff.mu.Unlock()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	time.Sleep(50 * time.Millisecond)

	ff.mu.Lock()
	cancelled = append([]int64(nil), ff.cancelledIDs...)
	ff.mu.Unlock()
	if len(cancelled) != 1 {
		t.Fatalf("final PR main CI must NOT be cancelled, got %v", cancelled)
	}
}

func TestScenario10_DryRunMakesZeroMutatingCalls(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = true
	eng, ff, _, _ := newTestHarness(t, gp, nil)

	ff.addRepo("gewuyou/CoreGrid", "main-1")
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{Number: 1, HeadSHA: "h1", MergeBase: "main-0", Mergeable: true, Labels: []forge.Label{{ID: 1, Name: "merge-queue"}}})
	ff.setStatus("gewuyou/CoreGrid", "h1", "CI", "success")

	ctx := context.Background()
	_ = eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid")
	if len(ff.updateCalls) != 0 || len(ff.mergeCalls) != 0 || len(ff.comments) != 0 {
		t.Fatalf("dry-run must perform zero mutations: updates=%v merges=%v comments=%v", ff.updateCalls, ff.mergeCalls, ff.comments)
	}
}

func TestScenario11_AutoReadyEnrollmentAndGuards(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.EnrollmentMode = "auto_ready"
	gp.CancelSupersededMainCI = false
	eng, ff, _, st := newTestHarness(t, gp, nil)

	ff.addRepo("acme/core-engine", "main-0")
	// #1: unlabeled ready PR targeting main -> should auto-enroll and merge!
	ff.addPR("acme/core-engine", forge.PullRequest{Number: 1, Title: "feat: ready unlabeled", HeadSHA: "h1", MergeBase: "main-0", Mergeable: true})
	// #2: draft PR -> skipped
	ff.addPR("acme/core-engine", forge.PullRequest{Number: 2, Title: "feat: draft", Draft: true, HeadSHA: "h2", MergeBase: "main-0", Mergeable: true})
	// #3: WIP title -> skipped
	ff.addPR("acme/core-engine", forge.PullRequest{Number: 3, Title: "WIP: experimental", HeadSHA: "h3", MergeBase: "main-0", Mergeable: true})
	// #4: hold label -> skipped
	ff.addPR("acme/core-engine", forge.PullRequest{Number: 4, Title: "feat: held", HeadSHA: "h4", MergeBase: "main-0", Mergeable: true, Labels: []forge.Label{{ID: 9, Name: "do-not-merge"}}})
	// #5: non-default base branch without merge-queue label -> skipped
	ff.addPR("acme/core-engine", forge.PullRequest{Number: 5, Title: "feat: release branch", BaseBranch: "release/1.0", HeadSHA: "h5", MergeBase: "main-0", Mergeable: true})
	// #6: unlabeled ready PR that will fail CI -> ejected once, must NOT loop on same SHA, then auto re-enrolls on new commit!
	ff.addPR("acme/core-engine", forge.PullRequest{Number: 6, Title: "fix: flaky test", HeadSHA: "h6-bad", MergeBase: "main-0", Mergeable: true})

	ff.setStatus("acme/core-engine", "h1", "CI / verify", "success")

	ctx := context.Background()
	if err := eng.ReconcileRepo(ctx, "acme", "core-engine"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	if !ff.pulls["acme/core-engine#1"].Merged {
		t.Fatal("expected unlabeled PR #1 auto-enrolled and merged in auto_ready mode")
	}
	for _, skipped := range []int{2, 3, 4, 5} {
		if it, _ := st.GetOpenQueueItem(ctx, "acme/core-engine", skipped); it != nil {
			t.Fatalf("expected PR #%d skipped, got %+v", skipped, it)
		}
	}
	// PR #6 was promoted after #1 merged and updated its branch. Mark its updated SHA failed!
	updated6SHA := ff.pulls["acme/core-engine#6"].HeadSHA
	ff.setStatus("acme/core-engine", updated6SHA, "CI / verify", "failure")
	if err := eng.ReconcileRepo(ctx, "acme", "core-engine"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	if !ff.pulls["acme/core-engine#6"].HasLabel("merge-queue:failed") {
		t.Fatal("expected merge-queue:failed label added on ejection")
	}
	commentsAfterEject := len(ff.comments)
	// Reconciling again on the SAME failed SHA must NOT re-enroll or spam comments!
	if err := eng.ReconcileRepo(ctx, "acme", "core-engine"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}
	if it6, _ := st.GetOpenQueueItem(ctx, "acme/core-engine", 6); it6 != nil {
		t.Fatalf("expected PR #6 NOT to re-enroll on same failed SHA, got %+v", it6)
	}
	if len(ff.comments) != commentsAfterEject {
		t.Fatalf("expected zero extra comments on repeated reconcile, got %d vs %d", len(ff.comments), commentsAfterEject)
	}

	// Author pushes a new commit h6-fixed -> bot clears merge-queue:failed and auto re-enrolls & merges!
	ff.pulls["acme/core-engine#6"].HeadSHA = "h6-fixed"
	ff.pulls["acme/core-engine#6"].MergeBase = ff.branches["acme/core-engine:main"]
	ff.setStatus("acme/core-engine", "h6-fixed", "CI / verify", "success")
	if err := eng.ReconcileRepo(ctx, "acme", "core-engine"); err != nil {
		t.Fatalf("reconcile 4: %v", err)
	}
	if ff.pulls["acme/core-engine#6"].HasLabel("merge-queue:failed") {
		t.Fatal("expected merge-queue:failed cleared after new commit push")
	}
	if !ff.pulls["acme/core-engine#6"].Merged {
		t.Fatal("expected PR #6 auto-re-enrolled and merged after new commit push")
	}
}

func TestScenario12_TelemetryTimingEjectCategoriesAndManualRetry(t *testing.T) {
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.EnrollmentMode = "label"
	gp.CancelSupersededMainCI = false
	eng, ff, _, st := newTestHarness(t, gp, nil)

	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }

	ff.addRepo("gewuyou/CoreGrid", "main-1")
	q := []forge.Label{{ID: 1, Name: "merge-queue"}}
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{
		Number: 20, Title: "feat: behind base", HeadSHA: "h20", MergeBase: "main-0", Mergeable: true, Labels: q,
	})
	ff.addPR("gewuyou/CoreGrid", forge.PullRequest{
		Number: 21, Title: "fix: flaky", HeadSHA: "h21", MergeBase: "main-1", Mergeable: true, Labels: q,
	})

	ctx := context.Background()
	// Reconcile 1: PR #20 promotes, updates branch (+1), enters WAITING_CI; PR #21 stays QUEUED.
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile 1: %v", err)
	}
	// Advance clock by 3 minutes and pass PR #20 CI.
	now = now.Add(3 * time.Minute)
	updated20 := ff.pulls["gewuyou/CoreGrid#20"].HeadSHA
	ff.setStatus("gewuyou/CoreGrid", updated20, "CI", "success")
	// PR #21 will fail CI once promoted and updated.
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile 2: %v", err)
	}
	// Fail PR #21 CI after 2 minutes.
	now = now.Add(2 * time.Minute)
	updated21 := ff.pulls["gewuyou/CoreGrid#21"].HeadSHA
	ff.setStatus("gewuyou/CoreGrid", updated21, "CI", "failure")
	if err := eng.ReconcileRepo(ctx, "gewuyou", "CoreGrid"); err != nil {
		t.Fatalf("reconcile 3: %v", err)
	}

	hist, total, err := st.ListTerminalQueueItems(ctx, store.HistoryFilter{Limit: 10})
	if err != nil || total != 2 {
		t.Fatalf("expected 2 terminal items, got total=%d err=%v", total, err)
	}
	var mItem, eItem *domain.QueueItem
	for i := range hist {
		switch hist[i].PRNumber {
		case 20:
			mItem = &hist[i]
		case 21:
			eItem = &hist[i]
		}
	}
	if mItem == nil || !mItem.MergedByQueue || mItem.BranchUpdateCount != 1 || mItem.LeadTimeSec() == nil || *mItem.LeadTimeSec() != 180 {
		t.Fatalf("unexpected merged item telemetry: %+v", mItem)
	}
	if eItem == nil || eItem.EjectCategory != domain.EjectCIFailed || eItem.WaitTimeSec() == nil || *eItem.WaitTimeSec() != 180 {
		t.Fatalf("unexpected ejected item telemetry: %+v", eItem)
	}

	// Retry merged PR #20 -> ErrPRNotOpen.
	if err := eng.ManualRetry(ctx, "gewuyou", "CoreGrid", 20); !errors.Is(err, domain.ErrPRNotOpen) {
		t.Fatalf("expected ErrPRNotOpen retrying merged PR, got %v", err)
	}
	// Retry ejected open PR #21 -> clears failed label, re-adds queue label!
	if err := eng.ManualRetry(ctx, "gewuyou", "CoreGrid", 21); err != nil {
		t.Fatalf("manual retry #21 failed: %v", err)
	}
	pr21 := ff.pulls["gewuyou/CoreGrid#21"]
	if pr21.HasLabel("merge-queue:failed") || !pr21.HasLabel("merge-queue") {
		t.Fatalf("expected failed label removed and merge-queue re-added on retry, labels=%+v", pr21.Labels)
	}
}

func TestEngineOnReconciledCallbackFiresOnNoOpReconcile(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "reconcile-cb.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	ff := newFakeForge()
	ff.addRepo("acme/demo", "sha-base")
	pm, err := policy.NewManager(ctx, st, ff, &config.BootstrapPolicy{
		Global: domain.DefaultGlobalPolicy(),
	})
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	calls := 0
	eng := NewEngine(st, ff, pm, nil, slog.New(slog.NewTextHandler(io.Discard, nil))).
		WithOnReconciled(func() { calls++ })

	if err := eng.ReconcileRepo(ctx, "acme", "demo"); err != nil {
		t.Fatalf("ReconcileRepo: %v", err)
	}
	if calls != 1 {
		t.Fatalf("onReconciled calls = %d, want 1", calls)
	}
	if eng.RuntimeSnapshot().LastReconcileAt == nil {
		t.Fatal("expected LastReconcileAt to be populated")
	}
}
