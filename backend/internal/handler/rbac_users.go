package handler

import (
	"context"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
)

// GetUser fetches one console user by UUIDv7 ID.
func (s *Server) GetUser(ctx context.Context, request generated.GetUserRequestObject) (generated.GetUserResponseObject, error) {
	ctx = requestContext(ctx)
	if _, err := s.authorize(ctx, auth.CapUsersManage); err != nil {
		return nil, err
	}
	if !businessid.Valid(request.ID) {
		httpresponse.RecordRejection(ctx, "user_not_found", domain.ErrUserNotFound)
		return generated.GetUser404JSONResponse(buildErrorResponse(ctx, "user_not_found", "requested user was not found")), nil
	}
	u, err := s.store.GetUserByID(ctx, request.ID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		httpresponse.RecordRejection(ctx, "user_not_found", domain.ErrUserNotFound)
		return generated.GetUser404JSONResponse(buildErrorResponse(ctx, "user_not_found", "requested user was not found")), nil
	}
	return generated.GetUser200JSONResponse(s.toUserProfileDTO(*u)), nil
}

// CreateUser pre-provisions a console user assigned to a built-in or custom role.
func (s *Server) CreateUser(ctx context.Context, request generated.CreateUserRequestObject) (generated.CreateUserResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return generated.CreateUser400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "request body is required")), nil
	}
	username := strings.TrimSpace(request.Body.Username)
	roleSlug := domain.NormalizeRoleSlug(request.Body.Role)
	if username == "" || len(username) > 80 || roleSlug == "" {
		httpresponse.RecordRejection(ctx, "invalid_policy", domain.ErrInvalidPolicy)
		return generated.CreateUser400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "username and role are required")), nil
	}
	displayName := username
	if request.Body.DisplayName != nil && strings.TrimSpace(*request.Body.DisplayName) != "" {
		displayName = strings.TrimSpace(*request.Body.DisplayName)
	}
	email := ""
	if request.Body.Email != nil {
		email = strings.TrimSpace(*request.Body.Email)
	}
	source := "manual"
	if request.Body.Source != nil && strings.TrimSpace(*request.Body.Source) != "" {
		source = strings.TrimSpace(*request.Body.Source)
		if !isAllowedCreateUserSource(source) {
			httpresponse.RecordRejection(ctx, "invalid_policy", domain.ErrInvalidPolicy)
			return generated.CreateUser400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "unsupported user source")), nil
		}
	}
	disabled := false
	if request.Body.Disabled != nil {
		disabled = *request.Body.Disabled
	}

	created, err := s.store.CreateUser(ctx, domain.User{
		Username:    username,
		DisplayName: displayName,
		Email:       email,
		Source:      source,
		Role:        roleSlug,
		Disabled:    disabled,
	})
	if err != nil {
		switch {
		case isErr(err, domain.ErrRoleNotFound):
			httpresponse.RecordRejection(ctx, "role_not_found", err)
			return generated.CreateUser404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
		case isErr(err, domain.ErrUserAlreadyExists):
			httpresponse.RecordRejection(ctx, "user_already_exists", err)
			return generated.CreateUser409JSONResponse(buildErrorResponse(ctx, "user_already_exists", "a user with this username already exists")), nil
		case isErr(err, domain.ErrInvalidPolicy):
			httpresponse.RecordRejection(ctx, "invalid_policy", err)
			return generated.CreateUser400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "invalid user definition")), nil
		}
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionUserCreated,
		TargetType:    "user",
		TargetID:      created.ID,
		Summary:       fmt.Sprintf("Created user %s with role=%s", created.Username, created.Role),
		SummaryKey:    "audit_summary.user_created",
		SummaryParams: map[string]string{"username": created.Username, "role": created.Role},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"user_id": created.ID, "username": created.Username, "role": created.Role, "source": created.Source, "disabled": created.Disabled}),
	})
	return generated.CreateUser201JSONResponse(s.toUserProfileDTO(created)), nil
}

// DeleteUser removes a console user while preventing self-deletion and last-admin removal.
func (s *Server) DeleteUser(ctx context.Context, request generated.DeleteUserRequestObject) (generated.DeleteUserResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if !businessid.Valid(request.ID) {
		httpresponse.RecordRejection(ctx, "user_not_found", domain.ErrUserNotFound)
		return generated.DeleteUser404JSONResponse(buildErrorResponse(ctx, "user_not_found", "requested user was not found")), nil
	}
	if actor.UserID != "" && actor.UserID == request.ID {
		httpresponse.RecordRejection(ctx, "self_delete_forbidden", domain.ErrSelfDelete)
		return generated.DeleteUser409JSONResponse(buildErrorResponse(ctx, "self_delete_forbidden", "cannot delete your own account")), nil
	}
	existing, err := s.store.GetUserByID(ctx, request.ID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		httpresponse.RecordRejection(ctx, "user_not_found", domain.ErrUserNotFound)
		return generated.DeleteUser404JSONResponse(buildErrorResponse(ctx, "user_not_found", "requested user was not found")), nil
	}
	if err := s.store.DeleteUser(ctx, request.ID); err != nil {
		switch {
		case isErr(err, domain.ErrUserNotFound):
			httpresponse.RecordRejection(ctx, "user_not_found", err)
			return generated.DeleteUser404JSONResponse(buildErrorResponse(ctx, "user_not_found", "requested user was not found")), nil
		case isErr(err, domain.ErrLastAdmin):
			httpresponse.RecordRejection(ctx, "last_admin", err)
			return generated.DeleteUser409JSONResponse(buildErrorResponse(ctx, "last_admin", "cannot delete the last active administrator")), nil
		}
		return nil, err
	}
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionUserDeleted,
		TargetType:    "user",
		TargetID:      existing.ID,
		Summary:       fmt.Sprintf("Deleted user %s (role=%s)", existing.Username, existing.Role),
		SummaryKey:    "audit_summary.user_deleted",
		SummaryParams: map[string]string{"username": existing.Username, "role": existing.Role},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"user_id": existing.ID, "username": existing.Username, "role": existing.Role}),
	})
	return generated.DeleteUser200JSONResponse{Ok: true, Message: "user deleted"}, nil
}

func isAllowedCreateUserSource(source string) bool {
	switch source {
	case "manual", "gitea_oauth", "forgejo_oauth":
		return true
	default:
		return false
	}
}
