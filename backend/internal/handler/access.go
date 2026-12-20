package handler

import (
	"context"
	"fmt"
	"strconv"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
)

func (s *Server) ListUsers(ctx context.Context, _ generated.ListUsersRequestObject) (generated.ListUsersResponseObject, error) {
	ctx = requestContext(ctx)
	if _, err := s.authorize(ctx, auth.CapUsersManage); err != nil {
		return nil, err
	}
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]generated.UserProfile, 0, len(users))
	for _, u := range users {
		out = append(out, s.toUserProfileDTO(u))
	}
	return generated.ListUsers200JSONResponse{Users: out}, nil
}

func (s *Server) UpdateUser(ctx context.Context, request generated.UpdateUserRequestObject) (generated.UpdateUserResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if request.Body == nil || !auth.IsValidRole(string(request.Body.Role)) {
		return nil, domain.ErrInvalidPolicy
	}
	updated, err := s.store.UpdateUserRoleAndStatus(ctx, int64(request.ID), string(request.Body.Role), request.Body.Disabled)
	if err != nil {
		if isErr(err, domain.ErrLastAdmin) {
			httpresponse.RecordRejection(ctx, "last_admin", err)
			return generated.UpdateUser409JSONResponse{
				Code:      "last_admin",
				Message:   "cannot disable or demote the last active administrator",
				RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
			}, nil
		}
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryAccess,
		Action:       domain.AuditActionRoleUpdated,
		TargetType:   "user",
		TargetID:     strconv.FormatInt(updated.ID, 10),
		Summary:      fmt.Sprintf("Updated user %s to role=%s, disabled=%v", updated.Username, updated.Role, updated.Disabled),
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{"username": updated.Username, "role": updated.Role, "disabled": updated.Disabled}),
	})
	return generated.UpdateUser200JSONResponse(s.toUserProfileDTO(updated)), nil
}

func (s *Server) ListAuthSessions(ctx context.Context, _ generated.ListAuthSessionsRequestObject) (generated.ListAuthSessionsResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	filterUserID := actor.UserID
	if auth.Authorize(actor, auth.CapUsersManage) == nil {
		filterUserID = 0 // admins can inspect all active sessions
	}
	sessions, err := s.store.ListActiveAuthSessions(ctx, filterUserID)
	if err != nil {
		return nil, err
	}
	out := make([]generated.AuthSessionView, 0, len(sessions))
	for _, sess := range sessions {
		kind := generated.AuthSessionViewSessionKind("web")
		switch sess.SessionKind {
		case "cli":
			kind = generated.AuthSessionViewSessionKind("cli")
		case "mcp":
			kind = generated.AuthSessionViewSessionKind("mcp")
		}
		var roleCap *generated.UserRole
		if sess.RoleCap != "" {
			rc := generated.UserRole(sess.RoleCap)
			roleCap = &rc
		}
		var scopes *[]string
		if len(sess.Scopes) > 0 {
			cp := append([]string(nil), sess.Scopes...)
			scopes = &cp
		}
		out = append(out, generated.AuthSessionView{
			FamilyID:    sess.FamilyID,
			UserID:      int(sess.UserID),
			Username:    sess.Username,
			UserAgent:   sess.UserAgent,
			IP:          sess.IP,
			CreatedAt:   sess.CreatedAt,
			ExpiresAt:   sess.ExpiresAt,
			Current:     actor.SessionFamilyID != "" && actor.SessionFamilyID == sess.FamilyID,
			SessionKind: &kind,
			ClientName:  strPtrOrNil(sess.ClientName),
			RoleCap:     roleCap,
			Scopes:      scopes,
		})
	}
	return generated.ListAuthSessions200JSONResponse{Sessions: out}, nil
}

func (s *Server) RevokeAuthSession(ctx context.Context, request generated.RevokeAuthSessionRequestObject) (generated.RevokeAuthSessionResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	isAdmin := auth.Authorize(actor, auth.CapUsersManage) == nil
	if !isAdmin {
		// Verify session belongs to the caller before revoking.
		own, err := s.store.ListActiveAuthSessions(ctx, actor.UserID)
		if err != nil {
			return nil, err
		}
		found := false
		for _, sess := range own {
			if sess.FamilyID == request.FamilyID {
				found = true
				break
			}
		}
		if !found {
			return nil, domain.ErrForbidden
		}
	}
	if err := s.store.RevokeAuthSessionFamily(ctx, request.FamilyID); err != nil {
		return nil, err
	}
	famPrefix := request.FamilyID
	if len(famPrefix) > 8 {
		famPrefix = famPrefix[:8]
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryAccess,
		Action:       domain.AuditActionSessionRevoked,
		TargetType:   "session",
		TargetID:     famPrefix,
		Summary:      fmt.Sprintf("Revoked session family %s", famPrefix),
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{"family_prefix": famPrefix, "by_admin": isAdmin}),
	})
	return generated.RevokeAuthSession200JSONResponse{Ok: true, Message: "session family revoked"}, nil
}

func (s *Server) ListAPITokens(ctx context.Context, _ generated.ListAPITokensRequestObject) (generated.ListAPITokensResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	filterUserID := actor.UserID
	if auth.Authorize(actor, auth.CapUsersManage) == nil {
		filterUserID = 0
	}
	tokens, err := s.store.ListAPITokens(ctx, filterUserID)
	if err != nil {
		return nil, err
	}
	out := make([]generated.APITokenView, 0, len(tokens))
	for _, tok := range tokens {
		out = append(out, toAPITokenDTO(tok))
	}
	return generated.ListAPITokens200JSONResponse{Tokens: out}, nil
}

func (s *Server) CreateAPIToken(ctx context.Context, request generated.CreateAPITokenRequestObject) (generated.CreateAPITokenResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, domain.ErrInvalidPolicy
	}
	var scopes []string
	if request.Body.Scopes != nil {
		scopes = *request.Body.Scopes
	}
	expDays := 0
	if request.Body.ExpiresInDays != nil {
		expDays = *request.Body.ExpiresInDays
	}
	created, plain, err := s.authSvc.CreateServiceAPIToken(ctx, *actor, request.Body.Name, auth.Role(request.Body.Role), scopes, expDays)
	if err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryAccess,
		Action:       domain.AuditActionAPITokenCreated,
		TargetType:   "api_token",
		TargetID:     strconv.FormatInt(created.ID, 10),
		Summary:      fmt.Sprintf("Created service API token %q (%s..., role=%s)", created.Name, created.TokenPrefix, created.Role),
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{"token_id": created.ID, "name": created.Name, "token_prefix": created.TokenPrefix, "role": created.Role, "scopes": created.Scopes}),
	})
	return generated.CreateAPIToken201JSONResponse{
		Token:      toAPITokenDTO(created),
		PlainToken: plain,
	}, nil
}

func (s *Server) RevokeAPIToken(ctx context.Context, request generated.RevokeAPITokenRequestObject) (generated.RevokeAPITokenResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	isAdmin := auth.Authorize(actor, auth.CapUsersManage) == nil
	if err := s.store.RevokeAPIToken(ctx, int64(request.ID), actor.UserID, isAdmin); err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryAccess,
		Action:       domain.AuditActionAPITokenRevoked,
		TargetType:   "api_token",
		TargetID:     strconv.Itoa(request.ID),
		Summary:      fmt.Sprintf("Revoked service API token #%d", request.ID),
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{"token_id": request.ID, "by_admin": isAdmin}),
	})
	return generated.RevokeAPIToken200JSONResponse{Ok: true, Message: "api token revoked"}, nil
}

func (s *Server) toUserProfileDTO(u domain.User) generated.UserProfile {
	avatar := u.AvatarURL
	if s.authSvc != nil {
		avatar = s.authSvc.RewritePublicURL(avatar)
	}
	return generated.UserProfile{
		ID:          int(u.ID),
		Username:    u.Username,
		DisplayName: u.DisplayName,
		AvatarURL:   strPtrOrNil(avatar),
		Email:       strPtrOrNil(u.Email),
		Source:      u.Source,
		Role:        generated.UserRole(u.Role),
		Disabled:    u.Disabled,
		CreatedAt:   u.CreatedAt,
		LastLoginAt: timePtrOrNil(u.LastLoginAt),
	}
}

func toAPITokenDTO(tok domain.APIToken) generated.APITokenView {
	scopes := tok.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	return generated.APITokenView{
		ID:          int(tok.ID),
		Name:        tok.Name,
		UserID:      int(tok.UserID),
		Username:    tok.Username,
		Role:        generated.UserRole(tok.Role),
		Scopes:      scopes,
		TokenPrefix: tok.TokenPrefix,
		LastUsedAt:  tok.LastUsedAt,
		ExpiresAt:   tok.ExpiresAt,
		RevokedAt:   tok.RevokedAt,
		CreatedAt:   tok.CreatedAt,
	}
}
