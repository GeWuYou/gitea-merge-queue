package handler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/mcpserver"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

type mcpBackend struct {
	srv *Server
}

var _ mcpserver.Backend = (*mcpBackend)(nil)

// NewMCPBackend returns an in-process mcpserver.Backend backed directly by strict OpenAPI handlers on srv.
// Callers must pass a context carrying an authenticated *auth.Actor via auth.WithActor (no *gin.Context needed).
func NewMCPBackend(srv *Server) mcpserver.Backend {
	return &mcpBackend{srv: srv}
}

func formatMCPBackendErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, domain.ErrUnauthorized):
		return fmt.Errorf("401 unauthorized: %w", err)
	case errors.Is(err, domain.ErrForbidden):
		return fmt.Errorf("403 forbidden: %w", err)
	case errors.Is(err, domain.ErrNotFound):
		return fmt.Errorf("404 not found: %w", err)
	case errors.Is(err, domain.ErrInvalidPolicy):
		return fmt.Errorf("400 bad request: %w", err)
	case errors.Is(err, domain.ErrVersionConflict),
		errors.Is(err, domain.ErrAlreadyQueued),
		errors.Is(err, domain.ErrPRNotOpen),
		errors.Is(err, domain.ErrLastAdmin):
		return fmt.Errorf("409 conflict: %w", err)
	default:
		return err
	}
}

func (b *mcpBackend) DiagnosticBrief(ctx context.Context, window, repo string) (generated.DiagnosticBriefResponse, error) {
	var params generated.GetDiagnosticBriefParams
	if w := strings.TrimSpace(window); w != "" {
		v := generated.GetDiagnosticBriefParamsWindow(w)
		params.Window = &v
	}
	if r := strings.TrimSpace(repo); r != "" {
		params.Repo = &r
	}
	resp, err := b.srv.GetDiagnosticBrief(ctx, generated.GetDiagnosticBriefRequestObject{Params: params})
	if err != nil {
		return generated.DiagnosticBriefResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.GetDiagnosticBrief200JSONResponse); isOK {
		return generated.DiagnosticBriefResponse(ok), nil
	}
	return generated.DiagnosticBriefResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) Overview(ctx context.Context) (generated.OverviewResponse, error) {
	resp, err := b.srv.GetOverview(ctx, generated.GetOverviewRequestObject{})
	if err != nil {
		return generated.OverviewResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.GetOverview200JSONResponse); isOK {
		return generated.OverviewResponse(ok), nil
	}
	return generated.OverviewResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) Analytics(ctx context.Context, window, repo string) (generated.AnalyticsResponse, error) {
	var params generated.GetAnalyticsParams
	if w := strings.TrimSpace(window); w != "" {
		v := generated.GetAnalyticsParamsWindow(w)
		params.Window = &v
	}
	if r := strings.TrimSpace(repo); r != "" {
		params.Repo = &r
	}
	resp, err := b.srv.GetAnalytics(ctx, generated.GetAnalyticsRequestObject{Params: params})
	if err != nil {
		return generated.AnalyticsResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.GetAnalytics200JSONResponse); isOK {
		return generated.AnalyticsResponse(ok), nil
	}
	return generated.AnalyticsResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) GetRepoQueue(ctx context.Context, owner, repo string) (generated.RepoQueueView, error) {
	resp, err := b.srv.GetRepoQueue(ctx, generated.GetRepoQueueRequestObject{Owner: owner, Repo: repo})
	if err != nil {
		return generated.RepoQueueView{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.GetRepoQueue200JSONResponse); isOK {
		return generated.RepoQueueView(ok), nil
	}
	return generated.RepoQueueView{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ListQueues(ctx context.Context) (generated.QueueListResponse, error) {
	resp, err := b.srv.ListQueues(ctx, generated.ListQueuesRequestObject{})
	if err != nil {
		return generated.QueueListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListQueues200JSONResponse); isOK {
		return generated.QueueListResponse(ok), nil
	}
	return generated.QueueListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) QueueItemDiagnostics(ctx context.Context, owner, repo string, pr int, attemptID int64) (generated.QueueItemDiagnostics, error) {
	var params generated.GetQueueItemDiagnosticsParams
	if attemptID > 0 {
		id := attemptID
		params.AttemptID = &id
	}
	resp, err := b.srv.GetQueueItemDiagnostics(ctx, generated.GetQueueItemDiagnosticsRequestObject{
		Owner:  owner,
		Repo:   repo,
		Pr:     pr,
		Params: params,
	})
	if err != nil {
		return generated.QueueItemDiagnostics{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.GetQueueItemDiagnostics200JSONResponse:
		return generated.QueueItemDiagnostics(r), nil
	case generated.GetQueueItemDiagnostics404JSONResponse:
		return generated.QueueItemDiagnostics{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	default:
		return generated.QueueItemDiagnostics{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) ListQueueHistory(ctx context.Context, repo, state string, limit, offset int) (generated.QueueHistoryResponse, error) {
	var params generated.ListQueueHistoryParams
	if r := strings.TrimSpace(repo); r != "" {
		params.Repo = &r
	}
	if st := strings.TrimSpace(state); st != "" {
		v := generated.ListQueueHistoryParamsState(st)
		params.State = &v
	}
	if limit > 0 {
		l := limit
		params.Limit = &l
	}
	if offset > 0 {
		o := offset
		params.Offset = &o
	}
	resp, err := b.srv.ListQueueHistory(ctx, generated.ListQueueHistoryRequestObject{Params: params})
	if err != nil {
		return generated.QueueHistoryResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListQueueHistory200JSONResponse); isOK {
		return generated.QueueHistoryResponse(ok), nil
	}
	return generated.QueueHistoryResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ListEvents(ctx context.Context, repo, kind string, pr, limit, offset int) (generated.AuditEventListResponse, error) {
	var params generated.ListEventsParams
	if r := strings.TrimSpace(repo); r != "" {
		params.Repo = &r
	}
	if k := strings.TrimSpace(kind); k != "" {
		params.Kind = &k
	}
	if pr > 0 {
		p := pr
		params.Pr = &p
	}
	if limit > 0 {
		l := limit
		params.Limit = &l
	}
	if offset > 0 {
		o := offset
		params.Offset = &o
	}
	resp, err := b.srv.ListEvents(ctx, generated.ListEventsRequestObject{Params: params})
	if err != nil {
		return generated.AuditEventListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListEvents200JSONResponse); isOK {
		return generated.AuditEventListResponse(ok), nil
	}
	return generated.AuditEventListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ListRepos(ctx context.Context) (generated.RepoDiagnosticsListResponse, error) {
	resp, err := b.srv.ListRepos(ctx, generated.ListReposRequestObject{})
	if err != nil {
		return generated.RepoDiagnosticsListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListRepos200JSONResponse); isOK {
		return generated.RepoDiagnosticsListResponse(ok), nil
	}
	return generated.RepoDiagnosticsListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ListAvailableRepos(ctx context.Context, query string) (generated.AvailableReposResponse, error) {
	var params generated.ListAvailableReposParams
	if q := strings.TrimSpace(query); q != "" {
		params.Q = &q
	}
	resp, err := b.srv.ListAvailableRepos(ctx, generated.ListAvailableReposRequestObject{Params: params})
	if err != nil {
		return generated.AvailableReposResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListAvailableRepos200JSONResponse); isOK {
		return generated.AvailableReposResponse(ok), nil
	}
	return generated.AvailableReposResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) LinkRepo(ctx context.Context, owner, repo string, req generated.LinkRepoRequest) (generated.LinkRepoResponse, error) {
	body := req
	resp, err := b.srv.LinkRepo(ctx, generated.LinkRepoRequestObject{
		Owner: owner,
		Repo:  repo,
		Body:  &body,
	})
	if err != nil {
		return generated.LinkRepoResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.LinkRepo200JSONResponse); isOK {
		return generated.LinkRepoResponse(ok), nil
	}
	return generated.LinkRepoResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) UnlinkRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	resp, err := b.srv.UnlinkRepo(ctx, generated.UnlinkRepoRequestObject{Owner: owner, Repo: repo})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.UnlinkRepo200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) GetGlobalPolicy(ctx context.Context) (generated.GlobalPolicy, error) {
	resp, err := b.srv.GetGlobalPolicy(ctx, generated.GetGlobalPolicyRequestObject{})
	if err != nil {
		return generated.GlobalPolicy{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.GetGlobalPolicy200JSONResponse); isOK {
		return generated.GlobalPolicy(ok), nil
	}
	return generated.GlobalPolicy{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) PatchGlobalPolicy(ctx context.Context, patch railclient.PolicyPatch) (generated.GlobalPolicy, error) {
	for attempt := range 3 {
		cur, err := b.GetGlobalPolicy(ctx)
		if err != nil {
			return generated.GlobalPolicy{}, err
		}
		if patch.Enabled != nil {
			cur.Enabled = *patch.Enabled
		}
		if patch.DryRun != nil {
			cur.DryRun = *patch.DryRun
		}
		if patch.EnrollmentMode != nil {
			cur.EnrollmentMode = generated.EnrollmentMode(*patch.EnrollmentMode)
		}
		if patch.MergeMethod != nil {
			cur.MergeMethod = generated.GlobalPolicyMergeMethod(*patch.MergeMethod)
		}
		if patch.UpdateStyle != nil {
			cur.UpdateStyle = generated.GlobalPolicyUpdateStyle(*patch.UpdateStyle)
		}
		if patch.DeleteBranchAfterMerge != nil {
			cur.DeleteBranchAfterMerge = generated.GlobalPolicyDeleteBranchAfterMerge(*patch.DeleteBranchAfterMerge)
		}
		if patch.OnActivePush != nil {
			cur.OnActivePush = generated.GlobalPolicyOnActivePush(*patch.OnActivePush)
		}
		if patch.CancelSupersededMainCI != nil {
			cur.CancelSupersededMainCi = *patch.CancelSupersededMainCI
		}
		if patch.CancelQueuedPRCI != nil {
			v := *patch.CancelQueuedPRCI
			cur.CancelQueuedPrCi = &v
		}
		if patch.BatchEnabled != nil {
			v := *patch.BatchEnabled
			cur.BatchEnabled = &v
		}
		if patch.BatchMaxSize != nil {
			v := *patch.BatchMaxSize
			cur.BatchMaxSize = &v
		}
		if patch.BatchMinWaitSec != nil {
			v := *patch.BatchMinWaitSec
			cur.BatchMinWaitSec = &v
		}
		if patch.BatchFallbackStrategy != nil {
			v := generated.GlobalPolicyBatchFallbackStrategy(*patch.BatchFallbackStrategy)
			cur.BatchFallbackStrategy = &v
		}
		if patch.BatchCommitStyle != nil {
			v := generated.GlobalPolicyBatchCommitStyle(*patch.BatchCommitStyle)
			cur.BatchCommitStyle = &v
		}
		if patch.RepoAllowlist != nil {
			cur.RepoAllowlist = append([]string(nil), (*patch.RepoAllowlist)...)
		}
		if patch.RepoDenylist != nil {
			cur.RepoDenylist = append([]string(nil), (*patch.RepoDenylist)...)
		}

		body := cur
		resp, err := b.srv.UpdateGlobalPolicy(ctx, generated.UpdateGlobalPolicyRequestObject{Body: &body})
		if err != nil {
			if errors.Is(err, domain.ErrVersionConflict) && attempt < 2 {
				continue
			}
			return generated.GlobalPolicy{}, formatMCPBackendErr(err)
		}
		switch r := resp.(type) {
		case generated.UpdateGlobalPolicy200JSONResponse:
			return generated.GlobalPolicy(r), nil
		case generated.UpdateGlobalPolicy409JSONResponse:
			if attempt < 2 {
				continue
			}
			return generated.GlobalPolicy{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
		case generated.UpdateGlobalPolicy400JSONResponse:
			return generated.GlobalPolicy{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
		default:
			return generated.GlobalPolicy{}, fmt.Errorf("unexpected response type %T", resp)
		}
	}
	return generated.GlobalPolicy{}, fmt.Errorf("409 conflict: policy update conflict after retries")
}

func (b *mcpBackend) ListRepoOverrides(ctx context.Context) (generated.RepoOverrideListResponse, error) {
	resp, err := b.srv.ListRepoOverrides(ctx, generated.ListRepoOverridesRequestObject{})
	if err != nil {
		return generated.RepoOverrideListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListRepoOverrides200JSONResponse); isOK {
		return generated.RepoOverrideListResponse(ok), nil
	}
	return generated.RepoOverrideListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) PatchRepoOverride(ctx context.Context, owner, repo string, patch railclient.RepoOverridePatch) (generated.RepoOverride, error) {
	fullName := owner + "/" + repo
	cur := generated.RepoOverride{RepoFullName: fullName}
	if list, err := b.ListRepoOverrides(ctx); err == nil {
		for _, item := range list.Overrides {
			if strings.EqualFold(item.RepoFullName, fullName) {
				cur = item
				break
			}
		}
	}
	cur.RepoFullName = fullName
	if patch.Paused != nil {
		cur.Paused = *patch.Paused
	}
	if patch.DryRun != nil {
		v := *patch.DryRun
		cur.DryRun = &v
	}
	if patch.EnrollmentMode != nil {
		v := *patch.EnrollmentMode
		cur.EnrollmentMode = &v
	}
	if patch.MergeMethod != nil {
		v := *patch.MergeMethod
		cur.MergeMethod = &v
	}
	if patch.UpdateStyle != nil {
		v := *patch.UpdateStyle
		cur.UpdateStyle = &v
	}
	if patch.DeleteBranchAfterMerge != nil {
		v := *patch.DeleteBranchAfterMerge
		cur.DeleteBranchAfterMerge = &v
	}
	if patch.RequiredChecksMode != nil {
		v := *patch.RequiredChecksMode
		cur.RequiredChecksMode = &v
	}
	if patch.ExplicitRequiredChecks != nil {
		cp := append([]string(nil), (*patch.ExplicitRequiredChecks)...)
		cur.ExplicitRequiredChecks = &cp
	}
	if patch.OnActivePush != nil {
		v := *patch.OnActivePush
		cur.OnActivePush = &v
	}
	if patch.CITimeoutMin != nil {
		v := *patch.CITimeoutMin
		cur.CiTimeoutMin = &v
	}
	if patch.CancelSupersededMainCI != nil {
		v := *patch.CancelSupersededMainCI
		cur.CancelSupersededMainCi = &v
	}
	if patch.CancelQueuedPRCI != nil {
		v := *patch.CancelQueuedPRCI
		cur.CancelQueuedPrCi = &v
	}
	if patch.SupersededMainWorkflows != nil {
		cp := append([]string(nil), (*patch.SupersededMainWorkflows)...)
		cur.SupersededMainWorkflows = &cp
	}
	if patch.BatchEnabled != nil {
		v := *patch.BatchEnabled
		cur.BatchEnabled = &v
	}
	if patch.BatchMaxSize != nil {
		v := *patch.BatchMaxSize
		cur.BatchMaxSize = &v
	}
	if patch.BatchMinWaitSec != nil {
		v := *patch.BatchMinWaitSec
		cur.BatchMinWaitSec = &v
	}
	if patch.BatchFallbackStrategy != nil {
		v := *patch.BatchFallbackStrategy
		cur.BatchFallbackStrategy = &v
	}
	if patch.BatchCommitStyle != nil {
		v := *patch.BatchCommitStyle
		cur.BatchCommitStyle = &v
	}

	body := cur
	resp, err := b.srv.UpsertRepoOverride(ctx, generated.UpsertRepoOverrideRequestObject{
		Owner: owner,
		Repo:  repo,
		Body:  &body,
	})
	if err != nil {
		return generated.RepoOverride{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.UpsertRepoOverride200JSONResponse); isOK {
		return generated.RepoOverride(ok), nil
	}
	return generated.RepoOverride{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) DeleteRepoOverride(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	resp, err := b.srv.DeleteRepoOverride(ctx, generated.DeleteRepoOverrideRequestObject{Owner: owner, Repo: repo})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.DeleteRepoOverride200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ReconcileRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	resp, err := b.srv.ReconcileRepo(ctx, generated.ReconcileRepoRequestObject{Owner: owner, Repo: repo})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ReconcileRepo202JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) PauseRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	resp, err := b.srv.PauseRepo(ctx, generated.PauseRepoRequestObject{Owner: owner, Repo: repo})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.PauseRepo200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ResumeRepo(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	resp, err := b.srv.ResumeRepo(ctx, generated.ResumeRepoRequestObject{Owner: owner, Repo: repo})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ResumeRepo200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) AbortRepoBatch(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	resp, err := b.srv.AbortRepoBatch(ctx, generated.AbortRepoBatchRequestObject{Owner: owner, Repo: repo})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.AbortRepoBatch200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) RetryPR(ctx context.Context, owner, repo string, pr int) (generated.ActionResult, error) {
	resp, err := b.srv.RetryQueueItem(ctx, generated.RetryQueueItemRequestObject{Owner: owner, Repo: repo, Pr: pr})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.RetryQueueItem200JSONResponse:
		return generated.ActionResult(r), nil
	case generated.RetryQueueItem404JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	case generated.RetryQueueItem409JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) PromotePR(ctx context.Context, owner, repo string, pr int) (generated.ActionResult, error) {
	resp, err := b.srv.PromoteQueueItem(ctx, generated.PromoteQueueItemRequestObject{Owner: owner, Repo: repo, Pr: pr})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.PromoteQueueItem200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) EjectPR(ctx context.Context, owner, repo string, pr int, reason string) (generated.ActionResult, error) {
	var body *generated.EjectRequest
	if r := strings.TrimSpace(reason); r != "" {
		body = &generated.EjectRequest{Reason: &r}
	}
	resp, err := b.srv.EjectQueueItem(ctx, generated.EjectQueueItemRequestObject{
		Owner: owner,
		Repo:  repo,
		Pr:    pr,
		Body:  body,
	})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.EjectQueueItem200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) SyncRepoLabels(ctx context.Context, owner, repo string) (generated.SyncLabelsResponse, error) {
	resp, err := b.srv.SyncRepoLabels(ctx, generated.SyncRepoLabelsRequestObject{Owner: owner, Repo: repo})
	if err != nil {
		return generated.SyncLabelsResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.SyncRepoLabels200JSONResponse); isOK {
		return generated.SyncLabelsResponse(ok), nil
	}
	return generated.SyncLabelsResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) EnableRepoBatchPrerequisites(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	resp, err := b.srv.EnableRepoBatchPrerequisites(ctx, generated.EnableRepoBatchPrerequisitesRequestObject{Owner: owner, Repo: repo})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.EnableRepoBatchPrerequisites200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}
