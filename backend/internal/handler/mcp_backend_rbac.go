package handler

import (
	"context"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

func (b *mcpBackend) ListPermissions(ctx context.Context) (generated.PermissionListResponse, error) {
	resp, err := b.srv.ListPermissions(ctx, generated.ListPermissionsRequestObject{})
	if err != nil {
		return generated.PermissionListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListPermissions200JSONResponse); isOK {
		return generated.PermissionListResponse(ok), nil
	}
	return generated.PermissionListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) ListRoles(ctx context.Context) (generated.RoleListResponse, error) {
	resp, err := b.srv.ListRoles(ctx, generated.ListRolesRequestObject{})
	if err != nil {
		return generated.RoleListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListRoles200JSONResponse); isOK {
		return generated.RoleListResponse(ok), nil
	}
	return generated.RoleListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) GetRole(ctx context.Context, id string) (generated.RoleRecord, error) {
	resp, err := b.srv.GetRole(ctx, generated.GetRoleRequestObject{ID: strings.TrimSpace(id)})
	if err != nil {
		return generated.RoleRecord{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.GetRole200JSONResponse:
		return generated.RoleRecord(r), nil
	case generated.GetRole404JSONResponse:
		return generated.RoleRecord{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	default:
		return generated.RoleRecord{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) CreateRole(ctx context.Context, req generated.CreateRoleRequest) (generated.RoleRecord, error) {
	body := req
	resp, err := b.srv.CreateRole(ctx, generated.CreateRoleRequestObject{Body: &body})
	if err != nil {
		return generated.RoleRecord{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.CreateRole201JSONResponse:
		return generated.RoleRecord(r), nil
	case generated.CreateRole400JSONResponse:
		return generated.RoleRecord{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.CreateRole409JSONResponse:
		return generated.RoleRecord{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.RoleRecord{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) UpdateRole(ctx context.Context, id string, req generated.UpdateRoleRequest) (generated.RoleRecord, error) {
	body := req
	resp, err := b.srv.UpdateRole(ctx, generated.UpdateRoleRequestObject{
		ID:   strings.TrimSpace(id),
		Body: &body,
	})
	if err != nil {
		return generated.RoleRecord{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.UpdateRole200JSONResponse:
		return generated.RoleRecord(r), nil
	case generated.UpdateRole400JSONResponse:
		return generated.RoleRecord{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.UpdateRole403JSONResponse:
		return generated.RoleRecord{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	case generated.UpdateRole404JSONResponse:
		return generated.RoleRecord{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	case generated.UpdateRole409JSONResponse:
		return generated.RoleRecord{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.RoleRecord{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) DeleteRole(ctx context.Context, id string) (generated.ActionResult, error) {
	resp, err := b.srv.DeleteRole(ctx, generated.DeleteRoleRequestObject{ID: strings.TrimSpace(id)})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.DeleteRole200JSONResponse:
		return generated.ActionResult(r), nil
	case generated.DeleteRole403JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	case generated.DeleteRole404JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	case generated.DeleteRole409JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) SetRolePermissions(ctx context.Context, id string, req generated.SetRolePermissionsRequest) (generated.RoleRecord, error) {
	body := req
	resp, err := b.srv.SetRolePermissions(ctx, generated.SetRolePermissionsRequestObject{
		ID:   strings.TrimSpace(id),
		Body: &body,
	})
	if err != nil {
		return generated.RoleRecord{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.SetRolePermissions200JSONResponse:
		return generated.RoleRecord(r), nil
	case generated.SetRolePermissions400JSONResponse:
		return generated.RoleRecord{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.SetRolePermissions404JSONResponse:
		return generated.RoleRecord{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	case generated.SetRolePermissions409JSONResponse:
		return generated.RoleRecord{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.RoleRecord{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) GetUser(ctx context.Context, id string) (generated.UserProfile, error) {
	resp, err := b.srv.GetUser(ctx, generated.GetUserRequestObject{ID: strings.TrimSpace(id)})
	if err != nil {
		return generated.UserProfile{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.GetUser200JSONResponse:
		return generated.UserProfile(r), nil
	case generated.GetUser404JSONResponse:
		return generated.UserProfile{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	default:
		return generated.UserProfile{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) CreateUser(ctx context.Context, req generated.CreateUserRequest) (generated.UserProfile, error) {
	body := req
	resp, err := b.srv.CreateUser(ctx, generated.CreateUserRequestObject{Body: &body})
	if err != nil {
		return generated.UserProfile{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.CreateUser201JSONResponse:
		return generated.UserProfile(r), nil
	case generated.CreateUser400JSONResponse:
		return generated.UserProfile{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.CreateUser404JSONResponse:
		return generated.UserProfile{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	case generated.CreateUser409JSONResponse:
		return generated.UserProfile{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.UserProfile{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) DeleteUser(ctx context.Context, id string) (generated.ActionResult, error) {
	resp, err := b.srv.DeleteUser(ctx, generated.DeleteUserRequestObject{ID: strings.TrimSpace(id)})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.DeleteUser200JSONResponse:
		return generated.ActionResult(r), nil
	case generated.DeleteUser404JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	case generated.DeleteUser409JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
	}
}
