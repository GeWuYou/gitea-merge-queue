package handler

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func (b *mcpBackend) ListEvents(ctx context.Context, repo, kind string, pr, limit, offset int, cursor string) (generated.AuditEventListResponse, error) {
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
	if c := strings.TrimSpace(cursor); c != "" {
		params.Cursor = &c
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
	switch r := resp.(type) {
	case generated.ListEvents200JSONResponse:
		return generated.AuditEventListResponse(r), nil
	case generated.ListEvents400JSONResponse:
		return generated.AuditEventListResponse{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	default:
		return generated.AuditEventListResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) ListSecurityAuditLogs(ctx context.Context, query railclient.SecurityAuditQuery) (generated.SecurityAuditListResponse, error) {
	var params generated.ListSecurityAuditLogsParams
	if v := strings.TrimSpace(query.Category); v != "" {
		cat := generated.SecurityAuditCategory(v)
		params.Category = &cat
	}
	if v := strings.TrimSpace(query.Action); v != "" {
		params.Action = &v
	}
	if v := strings.TrimSpace(query.Result); v != "" {
		res := generated.SecurityAuditResult(v)
		params.Result = &res
	}
	if v := strings.TrimSpace(query.Actor); v != "" {
		params.Actor = &v
	}
	if v := strings.TrimSpace(query.Query); v != "" {
		params.Q = &v
	}
	if v := strings.TrimSpace(query.Since); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return generated.SecurityAuditListResponse{}, fmt.Errorf("400 bad request: invalid since timestamp: %w", err)
		}
		params.Since = &t
	}
	if v := strings.TrimSpace(query.Until); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return generated.SecurityAuditListResponse{}, fmt.Errorf("400 bad request: invalid until timestamp: %w", err)
		}
		params.Until = &t
	}
	if v := strings.TrimSpace(query.Cursor); v != "" {
		params.Cursor = &v
	}
	if query.Limit > 0 {
		l := query.Limit
		params.Limit = &l
	}
	if query.Offset > 0 {
		o := query.Offset
		params.Offset = &o
	}
	resp, err := b.srv.ListSecurityAuditLogs(ctx, generated.ListSecurityAuditLogsRequestObject{Params: params})
	if err != nil {
		return generated.SecurityAuditListResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.ListSecurityAuditLogs200JSONResponse:
		return generated.SecurityAuditListResponse(r), nil
	case generated.ListSecurityAuditLogs400JSONResponse:
		return generated.SecurityAuditListResponse{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.ListSecurityAuditLogs403JSONResponse:
		return generated.SecurityAuditListResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	default:
		return generated.SecurityAuditListResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) ReconcileAll(ctx context.Context) (generated.ActionResult, error) {
	resp, err := b.srv.ReconcileAllRepos(ctx, generated.ReconcileAllReposRequestObject{})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ReconcileAllRepos202JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ListRunnerPools(ctx context.Context) (generated.RunnerPoolListResponse, error) {
	resp, err := b.srv.ListRunnerPools(ctx, generated.ListRunnerPoolsRequestObject{})
	if err != nil {
		return generated.RunnerPoolListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListRunnerPools200JSONResponse); isOK {
		return generated.RunnerPoolListResponse(ok), nil
	}
	return generated.RunnerPoolListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) UpsertRunnerPool(ctx context.Context, name string, req generated.RunnerPool) (generated.RunnerPool, error) {
	body := req
	body.Name = name
	resp, err := b.srv.UpsertRunnerPool(ctx, generated.UpsertRunnerPoolRequestObject{
		Name: name,
		Body: &body,
	})
	if err != nil {
		return generated.RunnerPool{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.UpsertRunnerPool200JSONResponse); isOK {
		return generated.RunnerPool(ok), nil
	}
	return generated.RunnerPool{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) DeleteRunnerPool(ctx context.Context, name string) (generated.ActionResult, error) {
	resp, err := b.srv.DeleteRunnerPool(ctx, generated.DeleteRunnerPoolRequestObject{Name: name})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.DeleteRunnerPool200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ListUsers(ctx context.Context) (generated.UserListResponse, error) {
	resp, err := b.srv.ListUsers(ctx, generated.ListUsersRequestObject{})
	if err != nil {
		return generated.UserListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListUsers200JSONResponse); isOK {
		return generated.UserListResponse(ok), nil
	}
	return generated.UserListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) UpdateUser(ctx context.Context, id string, req generated.UpdateUserRequest) (generated.UserProfile, error) {
	body := req
	resp, err := b.srv.UpdateUser(ctx, generated.UpdateUserRequestObject{
		ID:   strings.TrimSpace(id),
		Body: &body,
	})
	if err != nil {
		return generated.UserProfile{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.UpdateUser200JSONResponse:
		return generated.UserProfile(r), nil
	case generated.UpdateUser404JSONResponse:
		return generated.UserProfile{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	case generated.UpdateUser409JSONResponse:
		return generated.UserProfile{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.UserProfile{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) ListAuthSessions(ctx context.Context) (generated.AuthSessionListResponse, error) {
	resp, err := b.srv.ListAuthSessions(ctx, generated.ListAuthSessionsRequestObject{})
	if err != nil {
		return generated.AuthSessionListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListAuthSessions200JSONResponse); isOK {
		return generated.AuthSessionListResponse(ok), nil
	}
	return generated.AuthSessionListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) RevokeAuthSession(ctx context.Context, familyID string) (generated.ActionResult, error) {
	resp, err := b.srv.RevokeAuthSession(ctx, generated.RevokeAuthSessionRequestObject{
		FamilyID: strings.TrimSpace(familyID),
	})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.RevokeAuthSession200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ListAPITokens(ctx context.Context) (generated.APITokenListResponse, error) {
	resp, err := b.srv.ListAPITokens(ctx, generated.ListAPITokensRequestObject{})
	if err != nil {
		return generated.APITokenListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListAPITokens200JSONResponse); isOK {
		return generated.APITokenListResponse(ok), nil
	}
	return generated.APITokenListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) CreateAPIToken(ctx context.Context, req generated.CreateAPITokenRequest) (generated.CreateAPITokenResponse, error) {
	body := req
	resp, err := b.srv.CreateAPIToken(ctx, generated.CreateAPITokenRequestObject{Body: &body})
	if err != nil {
		return generated.CreateAPITokenResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.CreateAPIToken201JSONResponse); isOK {
		return generated.CreateAPITokenResponse(ok), nil
	}
	return generated.CreateAPITokenResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) RevokeAPIToken(ctx context.Context, id string) (generated.ActionResult, error) {
	resp, err := b.srv.RevokeAPIToken(ctx, generated.RevokeAPITokenRequestObject{ID: strings.TrimSpace(id)})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.RevokeAPIToken200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ListPasskeys(ctx context.Context) (generated.PasskeyListResponse, error) {
	resp, err := b.srv.ListPasskeys(ctx, generated.ListPasskeysRequestObject{})
	if err != nil {
		return generated.PasskeyListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListPasskeys200JSONResponse); isOK {
		return generated.PasskeyListResponse(ok), nil
	}
	return generated.PasskeyListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) RenamePasskey(ctx context.Context, id, name string) (generated.PasskeyView, error) {
	body := generated.RenamePasskeyRequest{Name: strings.TrimSpace(name)}
	resp, err := b.srv.RenamePasskey(ctx, generated.RenamePasskeyRequestObject{
		ID:   strings.TrimSpace(id),
		Body: &body,
	})
	if err != nil {
		return generated.PasskeyView{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.RenamePasskey200JSONResponse); isOK {
		return generated.PasskeyView(ok), nil
	}
	return generated.PasskeyView{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) DeletePasskey(ctx context.Context, id string) (generated.ActionResult, error) {
	resp, err := b.srv.DeletePasskey(ctx, generated.DeletePasskeyRequestObject{ID: strings.TrimSpace(id)})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.DeletePasskey200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}
