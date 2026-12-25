package handler_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/railclient"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

type wave3CForge struct {
	stubForge
	openPRs []forge.PullRequest
}

func (f wave3CForge) GetRepo(_ context.Context, owner, repo string) (forge.Repository, error) {
	return forge.Repository{FullName: owner + "/" + repo, DefaultBranch: "main"}, nil
}

func (f wave3CForge) ListOpenPulls(_ context.Context, _, _ string) ([]forge.PullRequest, error) {
	return f.openPRs, nil
}

func (f wave3CForge) ListBranchProtections(_ context.Context, _, _ string) ([]forge.BranchProtection, error) {
	return nil, nil
}

func (f wave3CForge) ListPullReviews(_ context.Context, _, _ string, _ int) ([]forge.PullReview, error) {
	return nil, nil
}

type stubReplayer struct {
	replayed []int64
	err      error
}

func (r *stubReplayer) ReplayDelivery(_ context.Context, d domain.WebhookDelivery) error {
	if r.err != nil {
		return r.err
	}
	r.replayed = append(r.replayed, d.ID)
	return nil
}

func newWave3CHandlerFixture(t *testing.T, openPRs []forge.PullRequest, replayer handler.WebhookReplayer) (*handler.Server, *sqlite.Store, context.Context, context.Context) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "wave3c.db")
	st, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fc := &wave3CForge{openPRs: openPRs}
	pm, err := policy.NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("policy manager: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := scheduler.NewEngine(st, fc, pm, nil, logger)

	srv := handler.NewServer("v1.9.0-test", "http://gitea:3000", "admin-secret", st, pm, eng, nil).
		WithRuntimeInfo(handler.RuntimeInfo{SQLitePath: dbPath}).
		WithWebhookReplayer(replayer)

	adminUser, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	adminActor := &auth.Actor{
		UserID:       adminUser.ID,
		Username:     adminUser.Username,
		Role:         auth.RoleAdmin,
		AuthMethod:   "jwt",
		SessionKind:  "web",
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
	}
	scopedActor := &auth.Actor{
		UserID:       adminUser.ID,
		Username:     "scoped-bot",
		Role:         auth.RoleAdmin,
		AuthMethod:   "api_token",
		Capabilities: auth.CapabilitiesForRole(auth.RoleAdmin),
		AllowedRepos: []string{"acme/*"},
	}
	return srv, st, auth.WithActor(ctx, adminActor), auth.WithActor(ctx, scopedActor)
}

func TestHandlerRepoScopeAndBisectAndPreemptDTOs(t *testing.T) {
	replayer := &stubReplayer{}
	srv, st, adminCtx, scopedCtx := newWave3CHandlerFixture(t, nil, replayer)

	if _, err := srv.GetRepoQueue(scopedCtx, generated.GetRepoQueueRequestObject{Owner: "other", Repo: "svc"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for GetRepoQueue on other/svc, got %v", err)
	}
	if _, err := srv.PauseRepo(scopedCtx, generated.PauseRepoRequestObject{Owner: "other", Repo: "svc"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for PauseRepo on other/svc, got %v", err)
	}
	if _, err := srv.UpsertRepoOverride(scopedCtx, generated.UpsertRepoOverrideRequestObject{
		Owner: "other", Repo: "svc", Body: &generated.RepoOverride{RepoFullName: "other/svc"},
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for UpsertRepoOverride on other/svc, got %v", err)
	}

	now := time.Now().UTC()
	if _, err := st.CreateBatch(adminCtx, domain.QueueBatch{
		RepoFullName:   "acme/app",
		BaseBranch:     "main",
		BaseSHA:        "base1",
		CandidateKind:  domain.CandidateKindBisect,
		BisectParentID: "0195b4e2-3d9a-7000-8000-000000000099",
		BisectSide:     "left",
		BisectDepth:    2,
		BatchBranch:    "mq/bisect-1",
		BatchPRNumber:  55,
		BatchHeadSHA:   "head1",
		State:          domain.BatchWaitingCI,
		MemberPRs:      []int{1, 2},
		CreatedAt:      now,
		StateEnteredAt: now,
	}); err != nil {
		t.Fatalf("CreateBatch: %v", err)
	}
	qResp, err := srv.GetRepoQueue(scopedCtx, generated.GetRepoQueueRequestObject{Owner: "acme", Repo: "app"})
	if err != nil {
		t.Fatalf("GetRepoQueue(acme/app): %v", err)
	}
	qOK := qResp.(generated.GetRepoQueue200JSONResponse)
	if qOK.ActiveBatch == nil || qOK.ActiveBatch.CandidateKind == nil || *qOK.ActiveBatch.CandidateKind != generated.ActiveBatchViewCandidateKindBisect {
		t.Fatalf("expected CandidateKind=bisect on ActiveBatch, got %+v", qOK.ActiveBatch)
	}
	if qOK.ActiveBatch.BisectSide == nil || *qOK.ActiveBatch.BisectSide != "left" || qOK.ActiveBatch.BisectDepth == nil || *qOK.ActiveBatch.BisectDepth != 2 {
		t.Fatalf("expected bisect metadata on ActiveBatch, got %+v", qOK.ActiveBatch)
	}

	gpResp, err := srv.GetGlobalPolicy(adminCtx, generated.GetGlobalPolicyRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	gp := generated.GlobalPolicy(gpResp.(generated.GetGlobalPolicy200JSONResponse))
	preempt := true
	gp.PreemptOnUrgent = &preempt
	updResp, err := srv.UpdateGlobalPolicy(adminCtx, generated.UpdateGlobalPolicyRequestObject{Body: &gp})
	if err != nil {
		t.Fatal(err)
	}
	savedGP := updResp.(generated.UpdateGlobalPolicy200JSONResponse)
	if savedGP.PreemptOnUrgent == nil || !*savedGP.PreemptOnUrgent {
		t.Fatalf("expected PreemptOnUrgent=true on GlobalPolicy, got %+v", savedGP.PreemptOnUrgent)
	}
	ovResp, err := srv.UpsertRepoOverride(scopedCtx, generated.UpsertRepoOverrideRequestObject{
		Owner: "acme", Repo: "app",
		Body: &generated.RepoOverride{RepoFullName: "acme/app", PreemptOnUrgent: &preempt},
	})
	if err != nil {
		t.Fatalf("UpsertRepoOverride: %v", err)
	}
	savedOV := ovResp.(generated.UpsertRepoOverride200JSONResponse)
	if savedOV.PreemptOnUrgent == nil || !*savedOV.PreemptOnUrgent {
		t.Fatalf("expected PreemptOnUrgent=true on RepoOverride, got %+v", savedOV.PreemptOnUrgent)
	}
}

func seedAnalyticsLatencyAndFlakyData(ctx context.Context, t *testing.T, st *sqlite.Store, now time.Time) {
	t.Helper()
	durations := []struct{ lead, wait, ci int }{
		{100, 20, 80},
		{200, 40, 160},
		{500, 100, 400},
	}
	for idx, d := range durations {
		enq := now.Add(-time.Duration(d.lead+60) * time.Second)
		prom := enq.Add(time.Duration(d.wait) * time.Second)
		ciStart := enq.Add(time.Duration(d.lead-d.ci) * time.Second)
		comp := enq.Add(time.Duration(d.lead) * time.Second)
		item := domain.QueueItem{
			RepoFullName:  "acme/app",
			PRNumber:      10 + idx,
			BaseBranch:    "main",
			HeadBranch:    "feat",
			HeadSHA:       "sha",
			Title:         "PR",
			State:         domain.StateMerged,
			MergedByQueue: true,
			EnqueuedAt:    enq,
			PromotedAt:    prom,
			CIStartedAt:   ciStart,
			CompletedAt:   comp,
			UpdatedAt:     comp,
		}
		saved, err := st.UpsertQueueItem(ctx, item)
		if err != nil {
			t.Fatal(err)
		}
		if idx == 0 {
			saved.CIObservation = domain.CIObservation{
				Reason:     "ci_failed",
				ObservedAt: comp,
				FailedJobs: []domain.FailedJobSummary{{ID: 1, Name: "e2e (ubuntu, 1.22)", Conclusion: "failure"}},
			}
			if err := st.UpdateQueueItem(ctx, saved); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app",
		PRNumber:     99,
		BaseBranch:   "main",
		HeadBranch:   "q",
		HeadSHA:      "shaq",
		State:        domain.StateQueued,
		EnqueuedAt:   now.Add(-90 * time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := st.AppendEvent(ctx, domain.AuditEvent{
			RepoFullName:  "acme/app",
			PRNumber:      10,
			Kind:          string(domain.QueueEventCIFlakyRetried),
			Message:       "Auto-retried 1 failed job(s): e2e (ubuntu, 1.22)",
			MessageParams: map[string]string{"jobs": "e2e (ubuntu, 1.22)"},
			CreatedAt:     now.Add(-5 * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHandlerAnalyticsP95HealthScoreAndFlakyJobs(t *testing.T) {
	srv, st, adminCtx, _ := newWave3CHandlerFixture(t, nil, nil)
	seedAnalyticsLatencyAndFlakyData(adminCtx, t, st, time.Now().UTC())

	anResp, err := srv.GetAnalytics(adminCtx, generated.GetAnalyticsRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	an := anResp.(generated.GetAnalytics200JSONResponse)
	assertIntPtrEq(t, "P95LeadTimeSec", an.Summary.P95LeadTimeSec, 500)
	assertIntPtrEq(t, "P50WaitTimeSec", an.Summary.P50WaitTimeSec, 40)
	assertIntPtrEq(t, "P95WaitTimeSec", an.Summary.P95WaitTimeSec, 100)
	assertIntPtrEq(t, "P50CiTimeSec", an.Summary.P50CiTimeSec, 160)
	assertIntPtrEq(t, "P95CiTimeSec", an.Summary.P95CiTimeSec, 400)
	if an.Summary.OldestQueuedAgeSec == nil || *an.Summary.OldestQueuedAgeSec < 85 {
		t.Fatalf("expected OldestQueuedAgeSec>=85, got %v", an.Summary.OldestQueuedAgeSec)
	}
	if len(an.Repos) == 0 || an.Repos[0].HealthScore == nil || an.Repos[0].HealthScore.Score < 0 || an.Repos[0].HealthScore.Score > 100 {
		t.Fatalf("expected valid health_score on repo analytics, got %+v", an.Repos)
	}

	limit := 10
	flakyResp, err := srv.GetFlakyJobs(adminCtx, generated.GetFlakyJobsRequestObject{
		Params: generated.GetFlakyJobsParams{Limit: &limit},
	})
	if err != nil {
		t.Fatal(err)
	}
	flaky := flakyResp.(generated.GetFlakyJobs200JSONResponse)
	if len(flaky.Jobs) != 1 || flaky.Jobs[0].RetryCount != 2 || flaky.Jobs[0].FailedCount != 1 || flaky.Jobs[0].SuggestedGlob != "e2e (*)" {
		t.Fatalf("unexpected flaky jobs leaderboard: %+v", flaky.Jobs)
	}
}

func assertIntPtrEq(t *testing.T, name string, got *int, want int) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("expected %s=%d, got %v", name, want, got)
	}
}

func TestHandlerSimulatePolicyWebhooksTokensBackupsAndBundle(t *testing.T) {
	replayer := &stubReplayer{}
	openPRs := []forge.PullRequest{
		{Number: 1, Title: "Ready PR", Author: "alice", BaseBranch: "main", HeadSHA: "h1", Labels: []forge.Label{{Name: "merge-queue"}}},
		{Number: 2, Title: "Draft PR", Author: "bob", BaseBranch: "main", HeadSHA: "h2", Draft: true},
	}
	srv, st, adminCtx, scopedCtx := newWave3CHandlerFixture(t, openPRs, replayer)

	assertSimulatePolicyCases(adminCtx, scopedCtx, t, srv)
	acmeDeliveryID := assertWebhookDeliveryCases(adminCtx, scopedCtx, t, srv, st, replayer)
	rotatedTokenID := assertTokenLifecycleCases(adminCtx, t, srv)
	assertBackupsBundleAndMCPBackend(adminCtx, t, srv, acmeDeliveryID, rotatedTokenID)
}

func assertSimulatePolicyCases(adminCtx, scopedCtx context.Context, t *testing.T, srv *handler.Server) {
	t.Helper()
	simResp, err := srv.SimulatePolicy(scopedCtx, generated.SimulatePolicyRequestObject{
		Body: &generated.PolicySimulateRequest{Repo: "acme/app"},
	})
	if err != nil {
		t.Fatal(err)
	}
	simOK := simResp.(generated.SimulatePolicy200JSONResponse)
	if simOK.OpenPrsEvaluated != 2 || len(simOK.EligiblePrs) != 1 || len(simOK.RejectedPrs) != 1 {
		t.Fatalf("unexpected simulation result: %+v", simOK)
	}
	simForbidden, err := srv.SimulatePolicy(scopedCtx, generated.SimulatePolicyRequestObject{
		Body: &generated.PolicySimulateRequest{Repo: "other/repo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := simForbidden.(generated.SimulatePolicy403JSONResponse); !ok {
		t.Fatalf("expected 403 for out-of-scope SimulatePolicy, got %T", simForbidden)
	}
	simBad, err := srv.SimulatePolicy(adminCtx, generated.SimulatePolicyRequestObject{
		Body: &generated.PolicySimulateRequest{Repo: "not-a-repo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := simBad.(generated.SimulatePolicy400JSONResponse); !ok {
		t.Fatalf("expected 400 for invalid repo SimulatePolicy, got %T", simBad)
	}
}

func assertWebhookDeliveryCases(adminCtx, scopedCtx context.Context, t *testing.T, srv *handler.Server, st *sqlite.Store, replayer *stubReplayer) int64 {
	t.Helper()
	for _, d := range []domain.WebhookDelivery{
		{DeliveryID: "d-1", Event: "pull_request", RepoFullName: "acme/app", Outcome: "failed", PayloadJSON: `{"repository":{"full_name":"acme/app"}}`, Message: "err"},
		{DeliveryID: "d-2", Event: "push", RepoFullName: "other/repo", Outcome: "failed", PayloadJSON: `{"repository":{"full_name":"other/repo"}}`, Message: "err"},
	} {
		if err := st.AppendWebhookDelivery(adminCtx, d); err != nil {
			t.Fatal(err)
		}
	}
	scopedListResp, err := srv.ListWebhookDeliveries(scopedCtx, generated.ListWebhookDeliveriesRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	scopedList := scopedListResp.(generated.ListWebhookDeliveries200JSONResponse)
	if scopedList.Total != 1 || len(scopedList.Deliveries) != 1 || *scopedList.Deliveries[0].RepoFullName != "acme/app" {
		t.Fatalf("expected repo-scoped webhook delivery filter, got %+v", scopedList)
	}
	acmeDeliveryID := scopedList.Deliveries[0].ID

	adminListResp, _ := srv.ListWebhookDeliveries(adminCtx, generated.ListWebhookDeliveriesRequestObject{})
	var otherID int64
	for _, d := range adminListResp.(generated.ListWebhookDeliveries200JSONResponse).Deliveries {
		if d.RepoFullName != nil && *d.RepoFullName == "other/repo" {
			otherID = d.ID
		}
	}
	if getForbidden, err := srv.GetWebhookDelivery(scopedCtx, generated.GetWebhookDeliveryRequestObject{ID: otherID}); err != nil {
		t.Fatal(err)
	} else if _, ok := getForbidden.(generated.GetWebhookDelivery403JSONResponse); !ok {
		t.Fatalf("expected 403 for out-of-scope GetWebhookDelivery, got %T", getForbidden)
	}

	replayResp, err := srv.ReplayWebhookDelivery(scopedCtx, generated.ReplayWebhookDeliveryRequestObject{ID: acmeDeliveryID})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := replayResp.(generated.ReplayWebhookDelivery200JSONResponse); !ok || len(replayer.replayed) != 1 || replayer.replayed[0] != acmeDeliveryID {
		t.Fatalf("expected successful replay, got %T replayed=%v", replayResp, replayer.replayed)
	}
	detailResp, err := srv.GetWebhookDelivery(scopedCtx, generated.GetWebhookDeliveryRequestObject{ID: acmeDeliveryID})
	if err != nil {
		t.Fatal(err)
	}
	detail := detailResp.(generated.GetWebhookDelivery200JSONResponse)
	if detail.ReplayedAt == nil || detail.ReplayedBy == nil || *detail.ReplayedBy != "scoped-bot" {
		t.Fatalf("expected replayed metadata persisted, got %+v", detail)
	}
	return acmeDeliveryID
}

func assertTokenLifecycleCases(adminCtx context.Context, t *testing.T, srv *handler.Server) string {
	t.Helper()
	allowed := []string{"acme/*"}
	expDays := 7
	tokResp, err := srv.CreateAPIToken(adminCtx, generated.CreateAPITokenRequestObject{
		Body: &generated.CreateAPITokenRequest{
			Name:          "expiring-ci",
			Role:          generated.UserRoleOperator,
			AllowedRepos:  &allowed,
			ExpiresInDays: &expDays,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	createdTok := tokResp.(generated.CreateAPIToken201JSONResponse)
	if createdTok.Token.AllowedRepos == nil || len(*createdTok.Token.AllowedRepos) != 1 || (*createdTok.Token.AllowedRepos)[0] != "acme/*" {
		t.Fatalf("expected allowed_repos on created token, got %+v", createdTok.Token.AllowedRepos)
	}

	briefResp, err := srv.GetDiagnosticBrief(adminCtx, generated.GetDiagnosticBriefRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	foundExpiring := false
	for _, rec := range briefResp.(generated.GetDiagnosticBrief200JSONResponse).Recommendations {
		if rec.Code == "api_token_expiring" {
			foundExpiring = true
		}
	}
	if !foundExpiring {
		t.Fatalf("expected api_token_expiring finding in diagnostic brief")
	}

	rotResp, err := srv.RotateAPIToken(adminCtx, generated.RotateAPITokenRequestObject{ID: createdTok.Token.ID})
	if err != nil {
		t.Fatal(err)
	}
	rotated := rotResp.(generated.RotateAPIToken200JSONResponse)
	if rotated.Token.ID == createdTok.Token.ID || rotated.PlainToken == "" || rotated.Token.AllowedRepos == nil || (*rotated.Token.AllowedRepos)[0] != "acme/*" {
		t.Fatalf("unexpected rotated token: %+v", rotated)
	}
	rotConflict, err := srv.RotateAPIToken(adminCtx, generated.RotateAPITokenRequestObject{ID: createdTok.Token.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rotConflict.(generated.RotateAPIToken409JSONResponse); !ok {
		t.Fatalf("expected 409 when rotating revoked token, got %T", rotConflict)
	}
	return rotated.Token.ID
}

func assertBackupsBundleAndMCPBackend(adminCtx context.Context, t *testing.T, srv *handler.Server, acmeDeliveryID int64, rotatedTokenID string) {
	t.Helper()
	if _, err := srv.CreateSystemBackup(adminCtx, generated.CreateSystemBackupRequestObject{}); err != nil {
		t.Fatal(err)
	}
	verifyTrue := true
	bkpListResp, err := srv.ListSystemBackups(adminCtx, generated.ListSystemBackupsRequestObject{
		Params: generated.ListSystemBackupsParams{Verify: &verifyTrue},
	})
	if err != nil {
		t.Fatal(err)
	}
	bkpList := bkpListResp.(generated.ListSystemBackups200JSONResponse)
	if len(bkpList.Backups) != 1 || bkpList.Backups[0].QuickCheck != generated.SystemBackupItemQuickCheckOk {
		t.Fatalf("unexpected backup list: %+v", bkpList)
	}

	bundleResp, err := srv.CreateDiagnosticsBundle(adminCtx, generated.CreateDiagnosticsBundleRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	bundle := bundleResp.(generated.CreateDiagnosticsBundle200JSONResponse)
	if !bundle.Redacted || bundle.Version != "v1.9.0-test" || len(bundle.RecentEvents) > 50 {
		t.Fatalf("unexpected diagnostics bundle: redacted=%v version=%s events=%d", bundle.Redacted, bundle.Version, len(bundle.RecentEvents))
	}

	backend := handler.NewMCPBackend(srv)
	if _, err := backend.GetFlakyJobs(adminCtx, "7d", "acme/app", 10); err != nil {
		t.Fatalf("mcpBackend.GetFlakyJobs: %v", err)
	}
	if _, err := backend.SimulatePolicy(adminCtx, generated.PolicySimulateRequest{Repo: "acme/app"}); err != nil {
		t.Fatalf("mcpBackend.SimulatePolicy: %v", err)
	}
	if _, err := backend.ListWebhookDeliveries(adminCtx, railclient.WebhookDeliveryQuery{Limit: 10}); err != nil {
		t.Fatalf("mcpBackend.ListWebhookDeliveries: %v", err)
	}
	if _, err := backend.GetWebhookDelivery(adminCtx, acmeDeliveryID); err != nil {
		t.Fatalf("mcpBackend.GetWebhookDelivery: %v", err)
	}
	if _, err := backend.ReplayWebhookDelivery(adminCtx, acmeDeliveryID); err != nil {
		t.Fatalf("mcpBackend.ReplayWebhookDelivery: %v", err)
	}
	if _, err := backend.RotateAPIToken(adminCtx, rotatedTokenID); err != nil {
		t.Fatalf("mcpBackend.RotateAPIToken: %v", err)
	}
	if _, err := backend.ListSystemBackups(adminCtx, true); err != nil {
		t.Fatalf("mcpBackend.ListSystemBackups: %v", err)
	}
	if _, err := backend.CreateDiagnosticsBundle(adminCtx, generated.DiagnosticsBundleRequest{}); err != nil {
		t.Fatalf("mcpBackend.CreateDiagnosticsBundle: %v", err)
	}
}
