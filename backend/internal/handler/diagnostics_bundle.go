package handler

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

const apiTokenExpiringWarningHorizon = 14 * 24 * time.Hour

func appendExpiringTokenRecommendations(
	recs []generated.DiagnosticRecommendation,
	tokens []domain.APIToken,
	now time.Time,
) []generated.DiagnosticRecommendation {
	var expiring []string
	var soonest time.Duration
	for _, tok := range tokens {
		if tok.RevokedAt != nil && !tok.RevokedAt.IsZero() {
			continue
		}
		if tok.ExpiresAt == nil || tok.ExpiresAt.IsZero() {
			continue
		}
		remaining := tok.ExpiresAt.Sub(now)
		if remaining <= 0 || remaining > apiTokenExpiringWarningHorizon {
			continue
		}
		if len(expiring) == 0 || remaining < soonest {
			soonest = remaining
		}
		expiring = append(expiring, fmt.Sprintf("%s (%s...)", tok.Name, tok.TokenPrefix))
	}
	if len(expiring) == 0 {
		return recs
	}
	days := max(1, int(soonest.Hours()/24))
	return append(recs, generated.DiagnosticRecommendation{
		Severity:        generated.DiagnosticRecommendationSeverityWarning,
		Code:            "api_token_expiring",
		Title:           "Service API token(s) expiring within 14 days",
		Message:         fmt.Sprintf("%d active API token(s) expire within %d day(s): %s.", len(expiring), days, strings.Join(expiring, ", ")),
		SuggestedAction: "Rotate expiring API tokens via `mergerail tokens rotate <id>` or the Access settings console before expiration.",
	})
}

// CreateDiagnosticsBundle assembles a redacted JSON diagnostic snapshot for offline triage and support.
func (s *Server) CreateDiagnosticsBundle(ctx context.Context, request generated.CreateDiagnosticsBundleRequestObject) (generated.CreateDiagnosticsBundleResponseObject, error) {
	ctx = requestContext(ctx)
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		if isErr(err, domain.ErrForbidden) {
			return generated.CreateDiagnosticsBundle403JSONResponse(buildErrorResponse(ctx, "forbidden", err.Error())), nil
		}
		return nil, err
	}

	window := "7d"
	repoFilter := ""
	if request.Body != nil {
		if request.Body.Window != nil && strings.TrimSpace(string(*request.Body.Window)) != "" {
			window = strings.TrimSpace(string(*request.Body.Window))
		}
		if request.Body.Repo != nil {
			repoFilter = strings.TrimSpace(*request.Body.Repo)
		}
	}

	overview, err := s.computeOverview(ctx)
	if err != nil {
		return nil, err
	}
	brief, err := s.computeDiagnosticBrief(ctx, window, repoFilter)
	if err != nil {
		return nil, err
	}
	analyticsResp, err := s.computeAnalytics(ctx, window, repoFilter, 0)
	if err != nil {
		return nil, err
	}
	flakyJobs, err := s.computeFlakyJobs(ctx, window, repoFilter, 20)
	if err != nil {
		return nil, err
	}
	runners := s.currentRunnerTopologyDTO()
	events, _, err := s.store.ListEvents(ctx, store.EventFilter{
		RepoFullName: repoFilter,
		Limit:        50,
	})
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()

	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategorySystem,
		Action:        domain.AuditActionDiagnosticsBundleCreated,
		TargetType:    "diagnostics_bundle",
		TargetID:      analyticsResp.Window,
		Summary:       fmt.Sprintf("Generated redacted diagnostics bundle (window=%s, repo=%q)", analyticsResp.Window, repoFilter),
		SummaryKey:    "audit_summary.diagnostics_bundle_created",
		SummaryParams: map[string]string{"window": analyticsResp.Window, "repo": repoFilter},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{
			"window":        analyticsResp.Window,
			"repo":          repoFilter,
			"recent_events": len(events),
			"redacted":      true,
		}),
	})

	return generated.CreateDiagnosticsBundle200JSONResponse{
		GeneratedAt:     now,
		Version:         s.version,
		Window:          analyticsResp.Window,
		Repo:            strPtrOrNil(repoFilter),
		Redacted:        true,
		Overview:        overview,
		DiagnosticBrief: brief,
		Analytics:       analyticsResp,
		FlakyJobs:       flakyJobs,
		Runners:         runners,
		RecentEvents:    toAuditEventDTOs(events),
	}, nil
}
