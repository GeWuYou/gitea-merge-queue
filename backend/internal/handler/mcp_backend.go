package handler

import (
	"context"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/mcpserver"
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

func (b *mcpBackend) ListRunners(ctx context.Context) (generated.RunnerTopologyResponse, error) {
	resp, err := b.srv.ListRunners(ctx, generated.ListRunnersRequestObject{})
	if err != nil {
		return generated.RunnerTopologyResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListRunners200JSONResponse); isOK {
		return generated.RunnerTopologyResponse(ok), nil
	}
	return generated.RunnerTopologyResponse{}, fmt.Errorf("unexpected response type %T", resp)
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

func (b *mcpBackend) QueueItemDiagnostics(ctx context.Context, owner, repo string, pr int, attemptID string) (generated.QueueItemDiagnostics, error) {
	var params generated.GetQueueItemDiagnosticsParams
	if id := strings.TrimSpace(attemptID); id != "" {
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

func (b *mcpBackend) RerunFailedPR(ctx context.Context, owner, repo string, pr int) (generated.ActionResult, error) {
	resp, err := b.srv.RerunFailedQueueItem(ctx, generated.RerunFailedQueueItemRequestObject{Owner: owner, Repo: repo, Pr: pr})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.RerunFailedQueueItem200JSONResponse:
		return generated.ActionResult(r), nil
	case generated.RerunFailedQueueItem400JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.RerunFailedQueueItem404JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	case generated.RerunFailedQueueItem409JSONResponse:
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
