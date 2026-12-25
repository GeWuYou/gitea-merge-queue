package handler

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
)

// ListPermissions returns the canonical catalog of all 11 RBAC capabilities.
func (s *Server) ListPermissions(ctx context.Context, _ generated.ListPermissionsRequestObject) (generated.ListPermissionsResponseObject, error) {
	ctx = requestContext(ctx)
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	catalog := domain.PermissionCatalog()
	out := make([]generated.PermissionDefinition, 0, len(catalog))
	for _, p := range catalog {
		out = append(out, generated.PermissionDefinition{
			Key:           p.Key,
			Domain:        p.Domain,
			Description:   p.Description,
			IsDestructive: p.IsDestructive,
		})
	}
	return generated.ListPermissions200JSONResponse{Permissions: out}, nil
}

// ListRoles lists all built-in and custom RBAC roles with their permissions and user counts.
func (s *Server) ListRoles(ctx context.Context, _ generated.ListRolesRequestObject) (generated.ListRolesResponseObject, error) {
	ctx = requestContext(ctx)
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	roles, err := s.store.ListRoles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]generated.RoleRecord, 0, len(roles))
	for _, r := range roles {
		out = append(out, toRoleRecordDTO(r))
	}
	return generated.ListRoles200JSONResponse{Roles: out}, nil
}

// GetRole returns one RBAC role by UUIDv7 ID.
func (s *Server) GetRole(ctx context.Context, request generated.GetRoleRequestObject) (generated.GetRoleResponseObject, error) {
	ctx = requestContext(ctx)
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	if !businessid.Valid(request.ID) {
		httpresponse.RecordRejection(ctx, "role_not_found", domain.ErrRoleNotFound)
		return generated.GetRole404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
	}
	rec, err := s.store.GetRoleByID(ctx, request.ID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		httpresponse.RecordRejection(ctx, "role_not_found", domain.ErrRoleNotFound)
		return generated.GetRole404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
	}
	return generated.GetRole200JSONResponse(toRoleRecordDTO(*rec)), nil
}

// CreateRole creates a custom RBAC role and its initial capability assignments.
func (s *Server) CreateRole(ctx context.Context, request generated.CreateRoleRequestObject) (generated.CreateRoleResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return generated.CreateRole400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "request body is required")), nil
	}
	slug := domain.NormalizeRoleSlug(request.Body.Slug)
	name := strings.TrimSpace(request.Body.Name)
	desc := ""
	if request.Body.Description != nil {
		desc = strings.TrimSpace(*request.Body.Description)
	}
	rank := 15
	if request.Body.Rank != nil {
		rank = *request.Body.Rank
	}
	if !domain.IsValidRoleSlug(slug) || name == "" || len(name) > 80 || len(desc) > 500 || rank < 0 || rank > 1000 {
		httpresponse.RecordRejection(ctx, "invalid_policy", domain.ErrInvalidPolicy)
		return generated.CreateRole400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "invalid role slug, name, description, or rank")), nil
	}
	var perms []string
	if request.Body.Permissions != nil {
		perms, err = validateRoleCapabilities(*request.Body.Permissions)
		if err != nil {
			httpresponse.RecordRejection(ctx, "invalid_policy", err)
			return generated.CreateRole400JSONResponse(buildErrorResponse(ctx, "invalid_policy", err.Error())), nil
		}
	}

	created, err := s.store.CreateRole(ctx, domain.RoleRecord{
		Slug:        slug,
		Name:        name,
		Description: desc,
		Rank:        rank,
	}, perms)
	if err != nil {
		if isErr(err, domain.ErrRoleAlreadyExists) {
			httpresponse.RecordRejection(ctx, "role_already_exists", err)
			return generated.CreateRole409JSONResponse(buildErrorResponse(ctx, "role_already_exists", "a role with this slug already exists")), nil
		}
		if isErr(err, domain.ErrInvalidPolicy) {
			httpresponse.RecordRejection(ctx, "invalid_policy", err)
			return generated.CreateRole400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "invalid role definition")), nil
		}
		return nil, err
	}
	s.authSvc.InvalidateRoleCache()
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionRoleCreated,
		TargetType:    "role",
		TargetID:      created.ID,
		Summary:       fmt.Sprintf("Created custom role %s (%s) with %d permissions", created.Slug, created.Name, len(created.Permissions)),
		SummaryKey:    "audit_summary.role_created",
		SummaryParams: map[string]string{"slug": created.Slug, "name": created.Name, "count": strconv.Itoa(len(created.Permissions))},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"role_id": created.ID, "slug": created.Slug, "rank": created.Rank, "permissions": created.Permissions}),
	})
	return generated.CreateRole201JSONResponse(toRoleRecordDTO(created)), nil
}

// UpdateRole updates metadata (or slug for custom roles) on an existing RBAC role.
func (s *Server) UpdateRole(ctx context.Context, request generated.UpdateRoleRequestObject) (generated.UpdateRoleResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return generated.UpdateRole400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "request body is required")), nil
	}
	if !businessid.Valid(request.ID) {
		httpresponse.RecordRejection(ctx, "role_not_found", domain.ErrRoleNotFound)
		return generated.UpdateRole404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
	}
	existing, err := s.store.GetRoleByID(ctx, request.ID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		httpresponse.RecordRejection(ctx, "role_not_found", domain.ErrRoleNotFound)
		return generated.UpdateRole404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
	}
	next := *existing
	if request.Body.Slug != nil {
		next.Slug = domain.NormalizeRoleSlug(*request.Body.Slug)
	}
	if request.Body.Name != nil {
		next.Name = strings.TrimSpace(*request.Body.Name)
	}
	if request.Body.Description != nil {
		next.Description = strings.TrimSpace(*request.Body.Description)
	}
	if request.Body.Rank != nil {
		next.Rank = *request.Body.Rank
	}
	if next.Name == "" || len(next.Name) > 80 || len(next.Description) > 500 || next.Rank < 0 || next.Rank > 1000 {
		httpresponse.RecordRejection(ctx, "invalid_policy", domain.ErrInvalidPolicy)
		return generated.UpdateRole400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "invalid role metadata")), nil
	}
	if !existing.IsSystem && !domain.IsValidRoleSlug(next.Slug) {
		httpresponse.RecordRejection(ctx, "invalid_policy", domain.ErrInvalidPolicy)
		return generated.UpdateRole400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "invalid role slug")), nil
	}

	updated, err := s.store.UpdateRole(ctx, next)
	if err != nil {
		switch {
		case isErr(err, domain.ErrRoleNotFound):
			httpresponse.RecordRejection(ctx, "role_not_found", err)
			return generated.UpdateRole404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
		case isErr(err, domain.ErrSystemRoleProtected):
			httpresponse.RecordRejection(ctx, "system_role_protected", err)
			return generated.UpdateRole403JSONResponse(buildErrorResponse(ctx, "system_role_protected", "system role slug cannot be changed")), nil
		case isErr(err, domain.ErrRoleAlreadyExists):
			httpresponse.RecordRejection(ctx, "role_already_exists", err)
			return generated.UpdateRole409JSONResponse(buildErrorResponse(ctx, "role_already_exists", "a role with this slug already exists")), nil
		case isErr(err, domain.ErrInvalidPolicy):
			httpresponse.RecordRejection(ctx, "invalid_policy", err)
			return generated.UpdateRole400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "invalid role update")), nil
		}
		return nil, err
	}
	s.authSvc.InvalidateRoleCache()
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionRoleModified,
		TargetType:    "role",
		TargetID:      updated.ID,
		Summary:       fmt.Sprintf("Updated role %s (%s, rank=%d)", updated.Slug, updated.Name, updated.Rank),
		SummaryKey:    "audit_summary.role_modified",
		SummaryParams: map[string]string{"slug": updated.Slug, "name": updated.Name, "rank": strconv.Itoa(updated.Rank)},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"role_id": updated.ID, "slug": updated.Slug, "name": updated.Name, "rank": updated.Rank}),
	})
	return generated.UpdateRole200JSONResponse(toRoleRecordDTO(updated)), nil
}

// DeleteRole deletes a custom role when no users are assigned to it.
func (s *Server) DeleteRole(ctx context.Context, request generated.DeleteRoleRequestObject) (generated.DeleteRoleResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if !businessid.Valid(request.ID) {
		httpresponse.RecordRejection(ctx, "role_not_found", domain.ErrRoleNotFound)
		return generated.DeleteRole404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
	}
	existing, err := s.store.GetRoleByID(ctx, request.ID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		httpresponse.RecordRejection(ctx, "role_not_found", domain.ErrRoleNotFound)
		return generated.DeleteRole404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
	}
	if err := s.store.DeleteRole(ctx, request.ID); err != nil {
		switch {
		case isErr(err, domain.ErrRoleNotFound):
			httpresponse.RecordRejection(ctx, "role_not_found", err)
			return generated.DeleteRole404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
		case isErr(err, domain.ErrSystemRoleProtected):
			httpresponse.RecordRejection(ctx, "system_role_protected", err)
			return generated.DeleteRole403JSONResponse(buildErrorResponse(ctx, "system_role_protected", "system role cannot be deleted")), nil
		case isErr(err, domain.ErrRoleInUse):
			httpresponse.RecordRejection(ctx, "role_in_use", err)
			return generated.DeleteRole409JSONResponse(buildErrorResponse(ctx, "role_in_use", "role is still assigned to one or more users")), nil
		}
		return nil, err
	}
	s.authSvc.InvalidateRoleCache()
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionRoleDeleted,
		TargetType:    "role",
		TargetID:      existing.ID,
		Summary:       fmt.Sprintf("Deleted custom role %s (%s)", existing.Slug, existing.Name),
		SummaryKey:    "audit_summary.role_deleted",
		SummaryParams: map[string]string{"slug": existing.Slug, "name": existing.Name},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"role_id": existing.ID, "slug": existing.Slug}),
	})
	return generated.DeleteRole200JSONResponse{Ok: true, Message: "role deleted"}, nil
}

// SetRolePermissions atomically replaces all capability assignments for a role.
func (s *Server) SetRolePermissions(ctx context.Context, request generated.SetRolePermissionsRequestObject) (generated.SetRolePermissionsResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapUsersManage)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return generated.SetRolePermissions400JSONResponse(buildErrorResponse(ctx, "invalid_policy", "request body is required")), nil
	}
	if !businessid.Valid(request.ID) {
		httpresponse.RecordRejection(ctx, "role_not_found", domain.ErrRoleNotFound)
		return generated.SetRolePermissions404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
	}
	perms, err := validateRoleCapabilities(request.Body.Permissions)
	if err != nil {
		httpresponse.RecordRejection(ctx, "invalid_policy", err)
		return generated.SetRolePermissions400JSONResponse(buildErrorResponse(ctx, "invalid_policy", err.Error())), nil
	}

	updated, err := s.store.SetRolePermissions(ctx, request.ID, perms)
	if err != nil {
		switch {
		case isErr(err, domain.ErrRoleNotFound):
			httpresponse.RecordRejection(ctx, "role_not_found", err)
			return generated.SetRolePermissions404JSONResponse(buildErrorResponse(ctx, "role_not_found", "requested role was not found")), nil
		case isErr(err, domain.ErrAdminLockout):
			httpresponse.RecordRejection(ctx, "admin_lockout", err)
			return generated.SetRolePermissions409JSONResponse(buildErrorResponse(ctx, "admin_lockout", "built-in admin role must retain users.manage capability")), nil
		}
		return nil, err
	}
	s.authSvc.InvalidateRoleCache()
	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAccess,
		Action:        domain.AuditActionRolePermissionsUpdated,
		TargetType:    "role",
		TargetID:      updated.ID,
		Summary:       fmt.Sprintf("Updated permissions for role %s (%d capabilities)", updated.Slug, len(updated.Permissions)),
		SummaryKey:    "audit_summary.role_permissions_updated",
		SummaryParams: map[string]string{"slug": updated.Slug, "count": strconv.Itoa(len(updated.Permissions))},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"role_id": updated.ID, "slug": updated.Slug, "permissions": updated.Permissions}),
	})
	return generated.SetRolePermissions200JSONResponse(toRoleRecordDTO(updated)), nil
}

func validateRoleCapabilities(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		c := strings.TrimSpace(item)
		if c == "" {
			continue
		}
		if !auth.IsValidCapability(c) {
			return nil, fmt.Errorf("%w: unknown capability %q", domain.ErrInvalidPolicy, c)
		}
		if _, dup := seen[c]; dup {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	return out, nil
}

func toRoleRecordDTO(r domain.RoleRecord) generated.RoleRecord {
	perms := r.Permissions
	if perms == nil {
		perms = []string{}
	}
	return generated.RoleRecord{
		ID:          r.ID,
		Slug:        r.Slug,
		Name:        r.Name,
		Description: r.Description,
		IsSystem:    r.IsSystem,
		Rank:        r.Rank,
		Permissions: perms,
		UserCount:   r.UserCount,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}
