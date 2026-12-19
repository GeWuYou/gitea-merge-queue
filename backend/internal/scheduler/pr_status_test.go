package scheduler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

type statusTestForge struct {
	*fakeForge
	comments       []forge.IssueComment
	botID          int64
	listCalls      int
	createCalls    int
	edited         []int64
	lostCreate     bool
	hideNewComment bool
}

func (f *statusTestForge) ListIssueComments(_ context.Context, _, _ string, _ int) ([]forge.IssueComment, error) {
	f.listCalls++
	if f.hideNewComment {
		return nil, nil
	}
	return f.comments, nil
}

func (f *statusTestForge) CreateStatusComment(_ context.Context, _, _ string, _ int, body string) error {
	f.createCalls++
	f.comments = append(f.comments, forge.IssueComment{ID: 101, UserID: f.botID, Body: body})
	if f.lostCreate {
		f.hideNewComment = true
		return forge.ErrCommentCreateUnconfirmed
	}
	return nil
}

func (f *statusTestForge) EditIssueComment(_ context.Context, _, _ string, id int64, body string) error {
	f.edited = append(f.edited, id)
	for i := range f.comments {
		if f.comments[i].ID == id {
			f.comments[i].Body = body
			return nil
		}
	}
	return errors.New("missing fixture comment")
}

func newPRStatusTestFixture(t *testing.T) (*Engine, *statusTestForge) {
	t.Helper()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, _ := newTestHarness(t, gp, nil)
	fc := &statusTestForge{fakeForge: ff}
	eng.forge = fc
	bot, err := eng.ProbeForge(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fc.botID = bot.ID
	return eng.WithPRStatusRepos([]string{"Acme/App"}), fc
}

func TestPRStatusReusesOnlyMatchingBotCommentAndDeduplicates(t *testing.T) {
	ctx := context.Background()
	eng, fc := newPRStatusTestFixture(t)
	fc.comments = []forge.IssueComment{
		{ID: 11, UserID: fc.botID + 1, Body: prStatusMarker + "\nCopied marker"},
		{ID: 31, UserID: fc.botID, Body: "Unrelated bot comment"},
		{ID: 41, UserID: fc.botID, Body: prStatusMarker + "\nOld status"},
	}
	key := prStatusKey{repo: "acme/app", number: 7}
	request := prStatusRequest{repo: "acme/app", number: 7, defaultBranch: "main", body: prStatusMarker + "\nNew status"}
	publisher := eng.prStatuses
	publisher.receive(ctx, eng, key, request)
	listCalls := fc.listCalls
	publisher.receive(ctx, eng, key, request)
	if fc.createCalls != 0 || len(fc.edited) != 1 || fc.edited[0] != 41 || fc.listCalls != listCalls {
		t.Fatalf("remote comment was duplicated or the wrong author was edited: %+v", fc)
	}
	// A new publisher has no local state and must still find the same comment.
	engine := eng.WithPRStatusRepos([]string{"acme/app"})
	engine.prStatuses.receive(ctx, eng, key, request)
	if fc.listCalls <= listCalls || len(fc.edited) != 1 || fc.createCalls != 0 {
		t.Fatalf("restart did not reuse existing response body: %+v", fc)
	}
	request.body = prStatusMarker + "\nMerged"
	engine.prStatuses.receive(ctx, eng, key, request)
	if len(fc.edited) != 2 || fc.edited[1] != 41 {
		t.Fatalf("restart did not update the original comment: %+v", fc.edited)
	}
}

func TestPRStatusLostCreateResponseNeverRecreatesBeforeReadback(t *testing.T) {
	ctx := context.Background()
	eng, fc := newPRStatusTestFixture(t)
	fc.lostCreate = true
	fc.comments = []forge.IssueComment{{ID: 12, UserID: fc.botID + 1, Body: prStatusMarker + "\nCopied marker"}}
	key := prStatusKey{repo: "acme/app", number: 7}
	request := prStatusRequest{repo: "acme/app", number: 7, defaultBranch: "main", body: prStatusMarker + "\nInitial status"}
	publisher := eng.prStatuses
	publisher.receive(ctx, eng, key, request)
	delivery := publisher.deliveries[key]
	if !delivery.createUncertain || fc.createCalls != 1 {
		t.Fatalf("expected a pending write after the lost response: %+v", delivery)
	}
	publisher.deliver(ctx, eng, delivery)
	if !delivery.createUncertain || fc.createCalls != 1 || len(fc.edited) != 0 {
		t.Fatalf("the publisher repeated an unconfirmed write: %+v", fc)
	}
	fc.hideNewComment = false
	request.body = prStatusMarker + "\nFinal status"
	publisher.receive(ctx, eng, key, request)
	if delivery.createUncertain || fc.createCalls != 1 || len(fc.edited) != 1 || fc.edited[0] != 101 || fc.comments[1].Body != request.body {
		t.Fatalf("the candidate was not recovered and updated in place: %+v", fc)
	}
}

func TestPRStatusOnlySchedulesOptedInLiveRepositoriesAndKeepsMergeIndependent(t *testing.T) {
	ctx := context.Background()
	eng, fc := newPRStatusTestFixture(t)
	eng.WithPRStatusRepos([]string{"acme/app", "acme/dry-run"})
	dryRun := true
	if _, err := eng.policy.UpsertRepoOverride(ctx, domain.RepoOverride{RepoFullName: "acme/dry-run", DryRun: &dryRun}); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 40)
	for _, repo := range []string{"app", "dry-run", "unselected"} {
		fullName := "acme/" + repo
		fc.addRepo(fullName, "base")
		fc.addPR(fullName, forge.PullRequest{Number: 1, HeadSHA: sha, MergeBase: "base", Mergeable: true, Labels: []forge.Label{{ID: 1, Name: "merge-queue"}}})
		fc.setStatus(fullName, sha, "CI", "success")
		if err := eng.ReconcileRepo(ctx, "acme", repo); err != nil {
			t.Fatal(err)
		}
	}
	if len(eng.prStatuses.pending) != 1 || fc.listCalls != 0 || fc.createCalls != 0 ||
		!fc.pulls["acme/app#1"].Merged || !fc.pulls["acme/unselected#1"].Merged || fc.pulls["acme/dry-run#1"].Merged {
		t.Fatalf("comment scheduling blocked a merge or escaped the opted in live repository: %+v", eng.prStatuses.pending)
	}
	request := eng.prStatuses.pending[prStatusKey{repo: "acme/app", number: 1}]
	if !strings.Contains(request.body, "Merged.") || !strings.Contains(request.body, sha) {
		t.Fatalf("terminal summary missing: %q", request.body)
	}
}

func TestPRStatusDoesNotIncludeUnsafeRemoteDetails(t *testing.T) {
	now := time.Now()
	item := domain.QueueItem{
		State: domain.StateMerging, HeadSHA: "invalid\nunsafe content", MergeAttemptMethod: "merge",
		LastError: "private response", LastCIURL: "http://private.invalid",
	}
	batch := domain.QueueBatch{State: domain.BatchMerging, BatchHeadSHA: strings.Repeat("b", 40), LastError: "private forge response"}
	body := renderPRStatus(item, &batch, now, 15)
	if !strings.Contains(body, "Waiting for Forge to confirm the merge.") || !strings.Contains(body, batch.BatchHeadSHA) ||
		strings.Contains(body, "private") || strings.Contains(body, "unsafe") {
		t.Fatalf("unexpected comment: %q", body)
	}
}

func TestPRStatusHotReloadPolicyWithoutEnvRepos(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.PRStatusCommentEnabled = false
	eng, ff, _, _ := newTestHarness(t, gp, nil)
	fc := &statusTestForge{fakeForge: ff}
	eng.forge = fc
	bot, err := eng.ProbeForge(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fc.botID = bot.ID
	// Initialize with EMPTY env repos — publisher must still be created for hot-reload!
	eng.WithPRStatusRepos(nil)
	if eng.prStatuses == nil {
		t.Fatal("expected prStatusPublisher initialized even when MERGERAIL_PR_STATUS_REPOS is empty")
	}

	sha := strings.Repeat("c", 40)
	fc.addRepo("acme/hot", "base")
	fc.addPR("acme/hot", forge.PullRequest{Number: 1, HeadSHA: sha, MergeBase: "base", Mergeable: true, Labels: []forge.Label{{ID: 1, Name: "merge-queue"}}})
	fc.setStatus("acme/hot", sha, "CI", "pending")
	if err := eng.ReconcileRepo(ctx, "acme", "hot"); err != nil {
		t.Fatal(err)
	}
	if len(eng.prStatuses.pending) != 0 {
		t.Fatalf("expected no PR status comment when policy flag disabled, got %+v", eng.prStatuses.pending)
	}

	// Enable PRStatusCommentEnabled hot via global policy without restart.
	cur := eng.policy.Global()
	cur.PRStatusCommentEnabled = true
	if _, err := eng.policy.UpdateGlobal(ctx, cur); err != nil {
		t.Fatal(err)
	}
	if err := eng.ReconcileRepo(ctx, "acme", "hot"); err != nil {
		t.Fatal(err)
	}
	key := prStatusKey{repo: "acme/hot", number: 1}
	req, ok := eng.prStatuses.pending[key]
	if !ok {
		t.Fatalf("expected PR status comment queued after hot-enabling policy, got %+v", eng.prStatuses.pending)
	}
	eng.prStatuses.receive(ctx, eng, key, req)
	if fc.createCalls != 1 {
		t.Fatalf("expected 1 created status comment, got %d", fc.createCalls)
	}

	// Per-repo override can disable it even when global is enabled.
	disabled := false
	if _, err := eng.policy.UpsertRepoOverride(ctx, domain.RepoOverride{
		RepoFullName:           "acme/hot",
		PRStatusCommentEnabled: &disabled,
	}); err != nil {
		t.Fatal(err)
	}
	eng.prStatuses.pending = make(map[prStatusKey]prStatusRequest)
	if err := eng.ReconcileRepo(ctx, "acme", "hot"); err != nil {
		t.Fatal(err)
	}
	if len(eng.prStatuses.pending) != 0 {
		t.Fatalf("expected repo override false to suppress PR status comment, got %+v", eng.prStatuses.pending)
	}
}
