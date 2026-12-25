package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/gin-gonic/gin"
)

// BeginPasskeyLogin starts a WebAuthn discoverable passkey authentication ceremony.
func (s *Server) BeginPasskeyLogin(ctx context.Context, _ generated.BeginPasskeyLoginRequestObject) (generated.BeginPasskeyLoginResponseObject, error) {
	ginCtx, _ := ctx.(*gin.Context)
	var httpReq *http.Request
	if ginCtx != nil {
		httpReq = ginCtx.Request
		if !s.authSvc.CheckTrustedOrigin(httpReq) {
			return nil, domain.ErrForbidden
		}
		if ok, retry := s.authSvc.AllowLoginRate(ginCtx.ClientIP()); !ok {
			return rateLimitedLoginResponse{
				body:       buildErrorResponse(ctx, "rate_limited", "too many login attempts; try again later"),
				retryAfter: auth.FormatRetryAfter(retry),
			}, nil
		}
	}

	challengeID, pubKeyObj, err := s.authSvc.BeginPasskeyLogin(httpReq)
	if err != nil {
		return nil, err
	}
	pubKeyMap, err := toJSONObjectMap(pubKeyObj)
	if err != nil {
		return nil, err
	}
	return generated.BeginPasskeyLogin200JSONResponse{
		ChallengeID: challengeID,
		PublicKey:   pubKeyMap,
	}, nil
}

// FinishPasskeyLogin completes a WebAuthn passkey login ceremony and issues a session.
func (s *Server) FinishPasskeyLogin(ctx context.Context, request generated.FinishPasskeyLoginRequestObject) (generated.FinishPasskeyLoginResponseObject, error) {
	ginCtx, _ := ctx.(*gin.Context)
	var httpReq *http.Request
	var ua, ip string
	if ginCtx != nil {
		httpReq = ginCtx.Request
		ua = ginCtx.Request.UserAgent()
		ip = ginCtx.ClientIP()
		if !s.authSvc.CheckTrustedOrigin(httpReq) {
			return nil, domain.ErrForbidden
		}
		if ok, retry := s.authSvc.AllowLoginRate(ip); !ok {
			return rateLimitedLoginResponse{
				body:       buildErrorResponse(ctx, "rate_limited", "too many login attempts; try again later"),
				retryAfter: auth.FormatRetryAfter(retry),
			}, nil
		}
	}
	reqCtx := requestContext(ctx)
	if request.Body == nil || strings.TrimSpace(request.Body.ChallengeID) == "" || len(request.Body.Credential) == 0 {
		return generated.FinishPasskeyLogin401JSONResponse(buildErrorResponse(reqCtx, "unauthorized", "missing passkey challenge or credential")), nil
	}
	rawCred, err := json.Marshal(request.Body.Credential)
	if err != nil {
		return generated.FinishPasskeyLogin401JSONResponse(buildErrorResponse(reqCtx, "unauthorized", "malformed passkey credential payload")), nil //nolint:nilerr // oapi-codegen strict handler encodes malformed payload as 401 response
	}

	pair, err := s.authSvc.FinishPasskeyLogin(reqCtx, request.Body.ChallengeID, rawCred, ua, ip)
	if err != nil {
		if isErr(err, domain.ErrUnauthorized) {
			return generated.FinishPasskeyLogin401JSONResponse(buildErrorResponse(reqCtx, "unauthorized", "passkey verification failed or expired")), nil
		}
		return nil, err
	}

	userProfile := s.actorToUserProfile(reqCtx, pair.Actor)
	caps := auth.CapabilityStrings(pair.Actor.Capabilities)
	return dualTokenCookieResponse{
		body: generated.LoginResponse{
			AuthRequired:  s.AuthRequired(),
			Authenticated: true,
			AccessToken:   pair.AccessToken,
			TokenType:     "Bearer",
			ExpiresIn:     pair.ExpiresInSec,
			User:          userProfile,
			Capabilities:  &caps,
		},
		refreshToken: pair.RefreshToken,
		maxAgeSec:    s.authSvc.RefreshTTLSeconds(),
		req:          httpReq,
	}, nil
}

// ListPasskeys lists registered WebAuthn passkeys visible to the caller.
func (s *Server) ListPasskeys(ctx context.Context, _ generated.ListPasskeysRequestObject) (generated.ListPasskeysResponseObject, error) {
	reqCtx := requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	filterUserID := actor.UserID
	if auth.Authorize(actor, auth.CapUsersManage) == nil {
		filterUserID = ""
	}
	items, err := s.store.ListPasskeys(reqCtx, filterUserID)
	if err != nil {
		return nil, err
	}
	out := make([]generated.PasskeyView, 0, len(items))
	for _, pk := range items {
		out = append(out, toPasskeyDTO(pk))
	}
	return generated.ListPasskeys200JSONResponse{Passkeys: out}, nil
}

// BeginPasskeyRegistration starts a WebAuthn passkey registration ceremony for the authenticated user.
func (s *Server) BeginPasskeyRegistration(ctx context.Context, _ generated.BeginPasskeyRegistrationRequestObject) (generated.BeginPasskeyRegistrationResponseObject, error) {
	ginCtx, _ := ctx.(*gin.Context)
	var httpReq *http.Request
	if ginCtx != nil {
		httpReq = ginCtx.Request
		if !s.authSvc.CheckTrustedOrigin(httpReq) {
			return nil, domain.ErrForbidden
		}
	}
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	reqCtx := requestContext(ctx)
	challengeID, pubKeyObj, err := s.authSvc.BeginPasskeyRegistration(reqCtx, *actor, httpReq)
	if err != nil {
		return nil, err
	}
	pubKeyMap, err := toJSONObjectMap(pubKeyObj)
	if err != nil {
		return nil, err
	}
	return generated.BeginPasskeyRegistration200JSONResponse{
		ChallengeID: challengeID,
		PublicKey:   pubKeyMap,
	}, nil
}

// FinishPasskeyRegistration verifies and stores a newly registered WebAuthn passkey.
func (s *Server) FinishPasskeyRegistration(ctx context.Context, request generated.FinishPasskeyRegistrationRequestObject) (generated.FinishPasskeyRegistrationResponseObject, error) {
	if ginCtx, ok := ctx.(*gin.Context); ok && ginCtx != nil {
		if !s.authSvc.CheckTrustedOrigin(ginCtx.Request) {
			return nil, domain.ErrForbidden
		}
	}
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	if request.Body == nil || strings.TrimSpace(request.Body.ChallengeID) == "" || len(request.Body.Credential) == 0 {
		return nil, fmt.Errorf("%w: missing passkey challenge or credential", domain.ErrInvalidPolicy)
	}
	name := ""
	if request.Body.Name != nil {
		name = *request.Body.Name
	}
	rawCred, err := json.Marshal(request.Body.Credential)
	if err != nil {
		return nil, fmt.Errorf("%w: malformed passkey credential payload", domain.ErrInvalidPolicy)
	}
	created, err := s.authSvc.FinishPasskeyRegistration(requestContext(ctx), *actor, request.Body.ChallengeID, name, rawCred)
	if err != nil {
		return nil, err
	}
	return generated.FinishPasskeyRegistration201JSONResponse(toPasskeyDTO(created)), nil
}

// RenamePasskey updates the display name of a registered passkey.
func (s *Server) RenamePasskey(ctx context.Context, request generated.RenamePasskeyRequestObject) (generated.RenamePasskeyResponseObject, error) {
	reqCtx := requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, domain.ErrInvalidPolicy
	}
	name := strings.TrimSpace(request.Body.Name)
	if name == "" || len(name) > 80 {
		return nil, fmt.Errorf("%w: passkey name must be 1..80 chars", domain.ErrInvalidPolicy)
	}
	if !businessid.Valid(request.ID) {
		return nil, domain.ErrNotFound
	}
	isAdmin := auth.Authorize(actor, auth.CapUsersManage) == nil
	if !isAdmin && auth.IsNonInteractiveActor(actor) {
		return nil, fmt.Errorf("%w: renaming passkeys requires an interactive web session or users.manage capability", domain.ErrForbidden)
	}
	updated, err := s.store.RenamePasskey(reqCtx, request.ID, actor.UserID, isAdmin, name)
	if err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:   domain.AuditCategoryAuth,
		Action:     domain.AuditActionPasskeyRenamed,
		TargetType: "passkey",
		TargetID:   request.ID,
		Summary:    fmt.Sprintf("Renamed passkey %s to %q", request.ID, updated.Name),
		SummaryKey: "audit_summary.passkey_renamed",
		SummaryParams: map[string]string{
			"id":   request.ID,
			"name": updated.Name,
		},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{"passkey_id": request.ID, "name": updated.Name}),
	})
	return generated.RenamePasskey200JSONResponse(toPasskeyDTO(updated)), nil
}

// DeletePasskey revokes and deletes a registered passkey by ID.
func (s *Server) DeletePasskey(ctx context.Context, request generated.DeletePasskeyRequestObject) (generated.DeletePasskeyResponseObject, error) {
	reqCtx := requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	if !businessid.Valid(request.ID) {
		return nil, domain.ErrNotFound
	}
	isAdmin := auth.Authorize(actor, auth.CapUsersManage) == nil
	if !isAdmin && auth.IsNonInteractiveActor(actor) {
		return nil, fmt.Errorf("%w: deleting passkeys requires an interactive web session or users.manage capability", domain.ErrForbidden)
	}
	if err := s.store.DeletePasskey(reqCtx, request.ID, actor.UserID, isAdmin); err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:   domain.AuditCategoryAuth,
		Action:     domain.AuditActionPasskeyDeleted,
		TargetType: "passkey",
		TargetID:   request.ID,
		Summary:    fmt.Sprintf("Deleted passkey %s", request.ID),
		SummaryKey: "audit_summary.passkey_deleted",
		SummaryParams: map[string]string{
			"id": request.ID,
		},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{"passkey_id": request.ID, "by_admin": isAdmin}),
	})
	return generated.DeletePasskey200JSONResponse{Ok: true, Message: "passkey deleted"}, nil
}

func toPasskeyDTO(pk domain.PasskeyCredential) generated.PasskeyView {
	transports := pk.Transports
	if transports == nil {
		transports = []string{}
	}
	return generated.PasskeyView{
		ID:             pk.ID,
		UserID:         pk.UserID,
		Username:       pk.Username,
		Name:           pk.Name,
		Transports:     transports,
		BackupEligible: pk.BackupEligible,
		BackupState:    pk.BackupState,
		CloneWarning:   pk.CloneWarning,
		LastUsedAt:     pk.LastUsedAt,
		CreatedAt:      pk.CreatedAt,
	}
}

func toJSONObjectMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
