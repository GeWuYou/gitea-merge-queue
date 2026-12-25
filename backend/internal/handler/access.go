package handler

import (
	"context"
	"fmt"
	"strconv"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
)

// ListUsers lists all console user accounts for administrators.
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

// UpdateUser updates a user's RBAC role and disabled state.
func (s *Server) UpdateUser(ctx context.Context, request generated.UpdateUserRequestObject) (generated.UpdateUserResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if request.Body == nil || domain.NormalizeRoleSlug(request.Body.Role) == "" || !businessid.Valid(request.ID) {
		return nil, domain.ErrInvalidPolicy
	}
	updated, err := s.store.UpdateUserRoleAndStatus(ctx, request.ID, request.Body.Role, request.Body.Disabled)
	if err != nil {
		switch {
		case isErr(err, domain.ErrLastAdmin):
			httpresponse.RecordRejection(ctx, "last_admin", err)
			return generated.UpdateUser409JSONResponse(buildErrorResponse(ctx, "last_admin", "cannot disable or demote the last active administrator")), nil
		case isErr(err, domain.ErrUserNotFound):
			httpresponse.RecordRejection(ctx, "user_not_found", err)
			return generated.UpdateUser404JSONResponse(buildErrorResponse(ctx, "user_not_found", "requested user was not found")), nil
		case isErr(err, domain.ErrRoleNotFound):
			httpresponse.RecordRejection(ctx, "role_not_found", err)
			return generated.UpdateUser404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
		}
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionRoleUpdated,
		TargetType:    "user",
		TargetID:      updated.ID,
		Summary:       fmt.Sprintf("Updated user %s to role=%s, disabled=%v", updated.Username, updated.Role, updated.Disabled),
		SummaryKey:    "audit_summary.role_updated",
		SummaryParams: map[string]string{"username": updated.Username, "role": updated.Role, "disabled": strconv.FormatBool(updated.Disabled)},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"username": updated.Username, "role": updated.Role, "disabled": updated.Disabled}),
	})
	return generated.UpdateUser200JSONResponse(s.toUserProfileDTO(updated)), nil
}

// ListAuthSessions lists active authentication session families visible to the caller.
func (s *Server) ListAuthSessions(ctx context.Context, _ generated.ListAuthSessionsRequestObject) (generated.ListAuthSessionsResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	filterUserID := actor.UserID
	if auth.Authorize(actor, auth.CapUsersManage) == nil {
		filterUserID = "" // admins can inspect all active sessions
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
			UserID:      sess.UserID,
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

// RevokeAuthSession revokes a refresh-token session family by ID.
func (s *Server) RevokeAuthSession(ctx context.Context, request generated.RevokeAuthSessionRequestObject) (generated.RevokeAuthSessionResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	isAdmin := auth.Authorize(actor, auth.CapUsersManage) == nil
	if !isAdmin {
		if auth.IsNonInteractiveActor(actor) {
			return nil, fmt.Errorf("%w: revoking sessions requires an interactive web session or users.manage capability", domain.ErrForbidden)
		}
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
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionSessionRevoked,
		TargetType:    "session",
		TargetID:      famPrefix,
		Summary:       fmt.Sprintf("Revoked session family %s", famPrefix),
		SummaryKey:    "audit_summary.session_revoked",
		SummaryParams: map[string]string{"family": famPrefix},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"family_prefix": famPrefix, "by_admin": isAdmin}),
	})
	return generated.RevokeAuthSession200JSONResponse{Ok: true, Message: "session family revoked"}, nil
}

// ListAPITokens lists service API tokens visible to the caller.
func (s *Server) ListAPITokens(ctx context.Context, _ generated.ListAPITokensRequestObject) (generated.ListAPITokensResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	filterUserID := actor.UserID
	if auth.Authorize(actor, auth.CapUsersManage) == nil {
		filterUserID = ""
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

// CreateAPIToken issues a new revocable service API token.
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
	var allowedRepos []string
	if request.Body.AllowedRepos != nil {
		allowedRepos = *request.Body.AllowedRepos
	}
	expDays := 0
	if request.Body.ExpiresInDays != nil {
		expDays = *request.Body.ExpiresInDays
	}
	created, plain, err := s.authSvc.CreateScopedAPIToken(ctx, *actor, request.Body.Name, auth.Role(request.Body.Role), scopes, allowedRepos, expDays)
	if err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionAPITokenCreated,
		TargetType:    "api_token",
		TargetID:      created.ID,
		Summary:       fmt.Sprintf("Created service API token %q (%s..., role=%s)", created.Name, created.TokenPrefix, created.Role),
		SummaryKey:    "audit_summary.api_token_created",
		SummaryParams: map[string]string{"name": created.Name, "prefix": created.TokenPrefix, "role": created.Role},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"token_id": created.ID, "name": created.Name, "token_prefix": created.TokenPrefix, "role": created.Role, "scopes": created.Scopes, "allowed_repos": created.AllowedRepos}),
	})
	return generated.CreateAPIToken201JSONResponse{
		Token:      toAPITokenDTO(created),
		PlainToken: plain,
	}, nil
}

// RotateAPIToken rotates an active non-revoked API token, returning the newly minted plaintext secret once.
func (s *Server) RotateAPIToken(ctx context.Context, request generated.RotateAPITokenRequestObject) (generated.RotateAPITokenResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		if isErr(err, domain.ErrForbidden) {
			return generated.RotateAPIToken403JSONResponse(buildErrorResponse(ctx, "forbidden", err.Error())), nil
		}
		return nil, err
	}
	if !businessid.Valid(request.ID) {
		return generated.RotateAPIToken404JSONResponse(buildErrorResponse(ctx, "not_found", "api token not found")), nil
	}
	created, plain, err := s.authSvc.RotateAPIToken(ctx, *actor, request.ID)
	if err != nil {
		switch {
		case isErr(err, domain.ErrForbidden):
			httpresponse.RecordRejection(ctx, "forbidden", err)
			return generated.RotateAPIToken403JSONResponse(buildErrorResponse(ctx, "forbidden", err.Error())), nil
		case isErr(err, domain.ErrNotFound):
			httpresponse.RecordRejection(ctx, "not_found", err)
			return generated.RotateAPIToken404JSONResponse(buildErrorResponse(ctx, "not_found", err.Error())), nil
		case isErr(err, domain.ErrVersionConflict):
			httpresponse.RecordRejection(ctx, "token_conflict", err)
			return generated.RotateAPIToken409JSONResponse(buildErrorResponse(ctx, "token_conflict", err.Error())), nil
		default:
			return nil, err
		}
	}
	return generated.RotateAPIToken200JSONResponse{
		Token:      toAPITokenDTO(created),
		PlainToken: plain,
	}, nil
}

// RevokeAPIToken revokes a service API token by ID.
func (s *Server) RevokeAPIToken(ctx context.Context, request generated.RevokeAPITokenRequestObject) (generated.RevokeAPITokenResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	if !businessid.Valid(request.ID) {
		return nil, domain.ErrNotFound
	}
	isAdmin := auth.Authorize(actor, auth.CapUsersManage) == nil
	if !isAdmin && auth.IsNonInteractiveActor(actor) {
		return nil, fmt.Errorf("%w: revoking API tokens requires an interactive web session or users.manage capability", domain.ErrForbidden)
	}
	if err := s.store.RevokeAPIToken(ctx, request.ID, actor.UserID, isAdmin); err != nil {
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionAPITokenRevoked,
		TargetType:    "api_token",
		TargetID:      request.ID,
		Summary:       fmt.Sprintf("Revoked service API token %s", request.ID),
		SummaryKey:    "audit_summary.api_token_revoked",
		SummaryParams: map[string]string{"id": request.ID},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"token_id": request.ID, "by_admin": isAdmin}),
	})
	return generated.RevokeAPIToken200JSONResponse{Ok: true, Message: "api token revoked"}, nil
}

func (s *Server) toUserProfileDTO(u domain.User) generated.UserProfile {
	avatar := u.AvatarURL
	if s.authSvc != nil {
		avatar = s.authSvc.RewritePublicURL(avatar)
	}
	return generated.UserProfile{
		ID:          u.ID,
		Username:    u.Username,
		DisplayName: u.DisplayName,
		AvatarURL:   strPtrOrNil(avatar),
		Email:       strPtrOrNil(u.Email),
		Source:      u.Source,
		Role:        generated.UserRole(u.Role),
		RoleID:      strPtrOrNil(u.RoleID),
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
	var allowedRepos *[]string
	if len(tok.AllowedRepos) > 0 {
		cp := append([]string(nil), tok.AllowedRepos...)
		allowedRepos = &cp
	}
	return generated.APITokenView{
		ID:           tok.ID,
		Name:         tok.Name,
		UserID:       tok.UserID,
		Username:     tok.Username,
		Role:         generated.UserRole(tok.Role),
		Scopes:       scopes,
		AllowedRepos: allowedRepos,
		TokenPrefix:  tok.TokenPrefix,
		LastUsedAt:   tok.LastUsedAt,
		ExpiresAt:    tok.ExpiresAt,
		RevokedAt:    tok.RevokedAt,
		CreatedAt:    tok.CreatedAt,
	}
}
