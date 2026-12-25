package handler

import (
	"context"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func (b *mcpBackend) GetFlakyJobs(ctx context.Context, window, repo string, limit int) (generated.FlakyJobsResponse, error) {
	var params generated.GetFlakyJobsParams
	if w := strings.TrimSpace(window); w != "" {
		v := generated.GetFlakyJobsParamsWindow(w)
		params.Window = &v
	}
	if r := strings.TrimSpace(repo); r != "" {
		params.Repo = &r
	}
	if limit > 0 {
		l := limit
		params.Limit = &l
	}
	resp, err := b.srv.GetFlakyJobs(ctx, generated.GetFlakyJobsRequestObject{Params: params})
	if err != nil {
		return generated.FlakyJobsResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.GetFlakyJobs200JSONResponse); isOK {
		return generated.FlakyJobsResponse(ok), nil
	}
	return generated.FlakyJobsResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) SimulatePolicy(ctx context.Context, req generated.PolicySimulateRequest) (generated.PolicySimulationResponse, error) {
	body := req
	resp, err := b.srv.SimulatePolicy(ctx, generated.SimulatePolicyRequestObject{Body: &body})
	if err != nil {
		return generated.PolicySimulationResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.SimulatePolicy200JSONResponse:
		return generated.PolicySimulationResponse(r), nil
	case generated.SimulatePolicy400JSONResponse:
		return generated.PolicySimulationResponse{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.SimulatePolicy403JSONResponse:
		return generated.PolicySimulationResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	default:
		return generated.PolicySimulationResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) ListWebhookDeliveries(ctx context.Context, query railclient.WebhookDeliveryQuery) (generated.WebhookDeliveryListResponse, error) {
	var params generated.ListWebhookDeliveriesParams
	if v := strings.TrimSpace(query.Repo); v != "" {
		params.Repo = &v
	}
	if v := strings.TrimSpace(query.Event); v != "" {
		params.Event = &v
	}
	if v := strings.TrimSpace(query.Outcome); v != "" {
		params.Outcome = &v
	}
	if query.Limit > 0 {
		l := query.Limit
		params.Limit = &l
	}
	if query.Offset > 0 {
		o := query.Offset
		params.Offset = &o
	}
	resp, err := b.srv.ListWebhookDeliveries(ctx, generated.ListWebhookDeliveriesRequestObject{Params: params})
	if err != nil {
		return generated.WebhookDeliveryListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListWebhookDeliveries200JSONResponse); isOK {
		return generated.WebhookDeliveryListResponse(ok), nil
	}
	return generated.WebhookDeliveryListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) GetWebhookDelivery(ctx context.Context, id int64) (generated.WebhookDeliveryDetail, error) {
	resp, err := b.srv.GetWebhookDelivery(ctx, generated.GetWebhookDeliveryRequestObject{ID: id})
	if err != nil {
		return generated.WebhookDeliveryDetail{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.GetWebhookDelivery200JSONResponse:
		return generated.WebhookDeliveryDetail(r), nil
	case generated.GetWebhookDelivery403JSONResponse:
		return generated.WebhookDeliveryDetail{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	case generated.GetWebhookDelivery404JSONResponse:
		return generated.WebhookDeliveryDetail{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	default:
		return generated.WebhookDeliveryDetail{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) ReplayWebhookDelivery(ctx context.Context, id int64) (generated.ActionResult, error) {
	resp, err := b.srv.ReplayWebhookDelivery(ctx, generated.ReplayWebhookDeliveryRequestObject{ID: id})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.ReplayWebhookDelivery200JSONResponse:
		return generated.ActionResult(r), nil
	case generated.ReplayWebhookDelivery400JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
	case generated.ReplayWebhookDelivery403JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	case generated.ReplayWebhookDelivery404JSONResponse:
		return generated.ActionResult{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	default:
		return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) RotateAPIToken(ctx context.Context, id string) (generated.CreateAPITokenResponse, error) {
	resp, err := b.srv.RotateAPIToken(ctx, generated.RotateAPITokenRequestObject{ID: strings.TrimSpace(id)})
	if err != nil {
		return generated.CreateAPITokenResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.RotateAPIToken200JSONResponse:
		return generated.CreateAPITokenResponse(r), nil
	case generated.RotateAPIToken403JSONResponse:
		return generated.CreateAPITokenResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	case generated.RotateAPIToken404JSONResponse:
		return generated.CreateAPITokenResponse{}, fmt.Errorf("404 not found (%s): %s", r.Code, r.Message)
	case generated.RotateAPIToken409JSONResponse:
		return generated.CreateAPITokenResponse{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
	default:
		return generated.CreateAPITokenResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) ListSystemBackups(ctx context.Context, verify bool) (generated.SystemBackupListResponse, error) {
	var params generated.ListSystemBackupsParams
	if verify {
		v := true
		params.Verify = &v
	}
	resp, err := b.srv.ListSystemBackups(ctx, generated.ListSystemBackupsRequestObject{Params: params})
	if err != nil {
		return generated.SystemBackupListResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.ListSystemBackups200JSONResponse:
		return generated.SystemBackupListResponse(r), nil
	case generated.ListSystemBackups403JSONResponse:
		return generated.SystemBackupListResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	default:
		return generated.SystemBackupListResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}

func (b *mcpBackend) CreateDiagnosticsBundle(ctx context.Context, req generated.DiagnosticsBundleRequest) (generated.DiagnosticsBundleResponse, error) {
	body := req
	resp, err := b.srv.CreateDiagnosticsBundle(ctx, generated.CreateDiagnosticsBundleRequestObject{Body: &body})
	if err != nil {
		return generated.DiagnosticsBundleResponse{}, formatMCPBackendErr(err)
	}
	switch r := resp.(type) {
	case generated.CreateDiagnosticsBundle200JSONResponse:
		return generated.DiagnosticsBundleResponse(r), nil
	case generated.CreateDiagnosticsBundle403JSONResponse:
		return generated.DiagnosticsBundleResponse{}, fmt.Errorf("403 forbidden (%s): %s", r.Code, r.Message)
	default:
		return generated.DiagnosticsBundleResponse{}, fmt.Errorf("unexpected response type %T", resp)
	}
}
