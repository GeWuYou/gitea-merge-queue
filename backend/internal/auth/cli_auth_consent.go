package auth

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func requireInteractiveConsentActor(actor Actor) error {
	if IsNonInteractiveActor(&actor) {
		return fmt.Errorf("%w: CLI authorization requests may only be approved or denied from an interactive browser session", domain.ErrForbidden)
	}
	return nil
}

type cliAuthRepoApprover interface {
	ApproveCLIAuthRequestWithRepos(
		ctx context.Context,
		id string,
		userID string,
		role string,
		scopes []string,
		allowedRepos []string,
		expiresInDays int,
		authCodeHash string,
		authCodeExpiresAt time.Time,
	) (domain.CLIAuthRequest, error)
}

// ApproveCLIAuthRequest approves a pending CLI authorization request with strict anti-privilege-escalation checks.
func (s *Service) ApproveCLIAuthRequest(
	ctx context.Context,
	id string,
	actor Actor,
	role Role,
	scopes []string,
	expiresInDays int,
) (CLIAuthApproveResult, error) {
	return s.ApproveCLIAuthRequestWithRepos(ctx, id, actor, role, scopes, nil, expiresInDays)
}

// ApproveCLIAuthRequestWithRepos approves a pending CLI/MCP authorization request with optional repository globs.
func (s *Service) ApproveCLIAuthRequestWithRepos(
	ctx context.Context,
	id string,
	actor Actor,
	role Role,
	scopes []string,
	allowedRepos []string,
	expiresInDays int,
) (CLIAuthApproveResult, error) {
	cleanScopes, err := s.validateCLIApprovalGrant(ctx, actor, role, scopes)
	if err != nil {
		return CLIAuthApproveResult{}, err
	}
	cleanRepos, err := normalizeAllowedRepos(actor, allowedRepos)
	if err != nil {
		return CLIAuthApproveResult{}, err
	}
	expiresInDays = s.clampCLIRefreshDays(expiresInDays)

	existing, err := s.loadPendingCLIAuthRequest(ctx, id)
	if err != nil {
		return CLIAuthApproveResult{}, err
	}
	userID, err := s.resolveApprovingUserID(ctx, actor)
	if err != nil {
		return CLIAuthApproveResult{}, err
	}

	now := s.now()
	var authCode, authCodeHash string
	authCodeExpiresAt := now.Add(CLIAuthCodeTTL)
	if existing.Mode() == "loopback" || existing.Mode() == "oauth_redirect" {
		authCode, err = randomTokenString(32)
		if err != nil {
			return CLIAuthApproveResult{}, err
		}
		authCodeHash = hashSecret(authCode)
	}

	var updated domain.CLIAuthRequest
	if approver, ok := s.store.(cliAuthRepoApprover); ok {
		updated, err = approver.ApproveCLIAuthRequestWithRepos(
			ctx, existing.ID, userID, string(role), cleanScopes, cleanRepos, expiresInDays,
			authCodeHash, authCodeExpiresAt,
		)
	} else {
		updated, err = s.store.ApproveCLIAuthRequest(
			ctx, existing.ID, userID, string(role), cleanScopes, expiresInDays,
			authCodeHash, authCodeExpiresAt,
		)
	}
	if err != nil {
		return CLIAuthApproveResult{}, err
	}

	mode := updated.Mode()
	callbackURL := buildApprovalCallbackURL(updated, mode, authCode)
	s.auditCLIApproval(ctx, actor, updated, mode, role, cleanScopes, expiresInDays)

	return CLIAuthApproveResult{
		Mode:        mode,
		CallbackURL: callbackURL,
	}, nil
}

func (s *Service) validateCLIApprovalGrant(ctx context.Context, actor Actor, role Role, scopes []string) ([]string, error) {
	if err := requireInteractiveConsentActor(actor); err != nil {
		return nil, err
	}
	if !s.IsKnownRole(ctx, string(role)) {
		return nil, fmt.Errorf("%w: invalid role %q", domain.ErrInvalidPolicy, role)
	}
	// Anti-privilege-escalation: never approve above the approving actor's own role.
	if s.RoleRank(ctx, role) > s.RoleRank(ctx, actor.Role) {
		return nil, fmt.Errorf("%w: cannot approve CLI session above your own role", domain.ErrForbidden)
	}

	cleanScopes := make([]string, 0, len(scopes))
	seen := make(map[string]bool, len(scopes))
	for _, raw := range scopes {
		sc := strings.TrimSpace(raw)
		if sc == "" || seen[sc] {
			continue
		}
		if !IsValidCapability(sc) {
			return nil, fmt.Errorf("%w: unknown capability scope %q", domain.ErrInvalidPolicy, sc)
		}
		seen[sc] = true
		cleanScopes = append(cleanScopes, sc)
	}

	// Verify the approving actor actually holds every effective capability being granted.
	for _, capNeeded := range s.ResolveEffectiveCapabilities(ctx, role, cleanScopes) {
		if err := Authorize(&actor, capNeeded); err != nil {
			return nil, fmt.Errorf("%w: cannot grant capability %s that you do not hold", domain.ErrForbidden, capNeeded)
		}
	}
	return cleanScopes, nil
}

func (s *Service) loadPendingCLIAuthRequest(ctx context.Context, id string) (*domain.CLIAuthRequest, error) {
	existing, err := s.store.GetCLIAuthRequestByID(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, fmt.Errorf("%w: cli auth request", domain.ErrNotFound)
	}
	if existing.Status != domain.CLIAuthStatusPending {
		return nil, fmt.Errorf("%w: authorization request is already %s", domain.ErrVersionConflict, existing.Status)
	}
	if s.now().After(existing.ExpiresAt) {
		return nil, fmt.Errorf("%w: authorization request expired", domain.ErrVersionConflict)
	}
	return existing, nil
}

func (s *Service) resolveApprovingUserID(ctx context.Context, actor Actor) (string, error) {
	if actor.UserID != "" {
		return actor.UserID, nil
	}
	u, err := s.store.EnsureBreakGlassUser(ctx)
	if err != nil {
		return "", err
	}
	return u.ID, nil
}

func buildApprovalCallbackURL(updated domain.CLIAuthRequest, mode, authCode string) string {
	switch mode {
	case "loopback":
		q := url.Values{}
		q.Set("code", authCode)
		q.Set("state", updated.ID)
		return updated.LoopbackURI + "?" + q.Encode()
	case "oauth_redirect":
		return appendOAuthCallbackParams(updated.LoopbackURI, map[string]string{
			"code":  authCode,
			"state": updated.OAuthState,
		})
	default:
		return ""
	}
}

func (s *Service) auditCLIApproval(
	ctx context.Context,
	actor Actor,
	updated domain.CLIAuthRequest,
	mode string,
	role Role,
	cleanScopes []string,
	expiresInDays int,
) {
	scopeSummary := "all role capabilities"
	if len(cleanScopes) > 0 {
		scopeSummary = strings.Join(cleanScopes, ",")
	}
	actorType, actorID, actorName := ActorAuditIdentity(&actor)
	if mode == "oauth_redirect" {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:      domain.AuditCategoryAuth,
			Action:        domain.AuditActionMCPApproved,
			Result:        domain.AuditResultSuccess,
			ActorType:     actorType,
			ActorID:       actorID,
			ActorName:     actorName,
			TargetType:    "mcp_oauth",
			TargetID:      shortID(updated.ID),
			Summary:       fmt.Sprintf("Approved MCP OAuth session for %q (role=%s, ttl=%dd, scopes=%s)", updated.ClientName, role, expiresInDays, scopeSummary),
			SummaryKey:    "audit_summary.mcp_approved",
			SummaryParams: map[string]string{"client": updated.ClientName, "role": string(role), "ttl_days": strconv.Itoa(expiresInDays), "scopes": scopeSummary},
			MetadataJSON: MarshalAuditMetadata(map[string]any{
				"client_name": updated.ClientName,
				"client_id":   updated.OAuthClientID,
				"mode":        mode,
				"role":        string(role),
				"ttl_days":    expiresInDays,
				"scopes":      cleanScopes,
			}),
		})
		return
	}
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionCLIApproved,
		Result:        domain.AuditResultSuccess,
		ActorType:     actorType,
		ActorID:       actorID,
		ActorName:     actorName,
		TargetType:    "cli_auth",
		TargetID:      shortID(updated.ID),
		Summary:       fmt.Sprintf("Approved CLI session for %q (mode=%s, role=%s, ttl=%dd, scopes=%s)", updated.ClientName, mode, role, expiresInDays, scopeSummary),
		SummaryKey:    "audit_summary.cli_approved",
		SummaryParams: map[string]string{"client": updated.ClientName, "mode": mode, "role": string(role), "ttl_days": strconv.Itoa(expiresInDays), "scopes": scopeSummary},
		MetadataJSON: MarshalAuditMetadata(map[string]any{
			"client_name": updated.ClientName,
			"mode":        mode,
			"role":        string(role),
			"ttl_days":    expiresInDays,
			"scopes":      cleanScopes,
		}),
	})
}

// DenyCLIAuthRequest rejects a pending CLI authorization request.
func (s *Service) DenyCLIAuthRequest(ctx context.Context, id string, actor Actor) error {
	_, err := s.DenyCLIAuthRequestWithResult(ctx, id, actor)
	return err
}

// DenyCLIAuthRequestWithResult rejects a pending CLI/MCP authorization request and returns any OAuth error callback URL.
func (s *Service) DenyCLIAuthRequestWithResult(ctx context.Context, id string, actor Actor) (CLIAuthDenyResult, error) {
	if err := requireInteractiveConsentActor(actor); err != nil {
		return CLIAuthDenyResult{}, err
	}
	existing, err := s.store.GetCLIAuthRequestByID(ctx, strings.TrimSpace(id))
	if err != nil {
		return CLIAuthDenyResult{}, err
	}
	if existing == nil {
		return CLIAuthDenyResult{}, fmt.Errorf("%w: cli auth request", domain.ErrNotFound)
	}
	if existing.Status == domain.CLIAuthStatusPending && s.now().After(existing.ExpiresAt) {
		return CLIAuthDenyResult{}, fmt.Errorf("%w: authorization request expired", domain.ErrVersionConflict)
	}
	if err := s.store.DenyCLIAuthRequest(ctx, existing.ID); err != nil {
		return CLIAuthDenyResult{}, err
	}
	actorType, actorID, actorName := ActorAuditIdentity(&actor)
	if existing.Mode() == "oauth_redirect" {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:      domain.AuditCategoryAuth,
			Action:        domain.AuditActionMCPDenied,
			Result:        domain.AuditResultDenied,
			ActorType:     actorType,
			ActorID:       actorID,
			ActorName:     actorName,
			TargetType:    "mcp_oauth",
			TargetID:      shortID(existing.ID),
			Summary:       fmt.Sprintf("Denied MCP OAuth authorization request %s for %q", shortID(existing.ID), existing.ClientName),
			SummaryKey:    "audit_summary.mcp_denied",
			SummaryParams: map[string]string{"id": shortID(existing.ID), "client": existing.ClientName},
			MetadataJSON:  MarshalAuditMetadata(map[string]any{"client_name": existing.ClientName, "client_id": existing.OAuthClientID}),
		})
	} else {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:      domain.AuditCategoryAuth,
			Action:        domain.AuditActionCLIDenied,
			Result:        domain.AuditResultDenied,
			ActorType:     actorType,
			ActorID:       actorID,
			ActorName:     actorName,
			TargetType:    "cli_auth",
			TargetID:      shortID(existing.ID),
			Summary:       fmt.Sprintf("Denied CLI authorization request %s for %q", shortID(existing.ID), existing.ClientName),
			SummaryKey:    "audit_summary.cli_denied",
			SummaryParams: map[string]string{"id": shortID(existing.ID), "client": existing.ClientName},
			MetadataJSON:  MarshalAuditMetadata(map[string]any{"client_name": existing.ClientName, "mode": existing.Mode()}),
		})
	}
	var res CLIAuthDenyResult
	if existing.Mode() == "oauth_redirect" && strings.TrimSpace(existing.LoopbackURI) != "" {
		res.CallbackURL = appendOAuthCallbackParams(existing.LoopbackURI, map[string]string{
			"error": "access_denied",
			"state": existing.OAuthState,
		})
	}
	return res, nil
}
