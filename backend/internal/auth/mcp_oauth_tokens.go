package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

// ExchangeMCPOAuthCode exchanges a one-time OAuth 2.1 authorization code + PKCE verifier
// for an audience-bound MCP Access JWT and rotating opaque Refresh Token.
func (s *Service) ExchangeMCPOAuthCode(
	ctx context.Context,
	clientID, code, codeVerifier, redirectURI, resource, userAgent, ip string,
) (TokenPair, *OAuthError, error) {
	req, oauthErr, err := s.validateMCPOAuthCodeGrant(ctx, clientID, code, codeVerifier, redirectURI, resource)
	if err != nil || oauthErr != nil {
		return TokenPair{}, oauthErr, err
	}

	consumed, err := s.store.ConsumeCLIAuthRequest(ctx, req.ID)
	if err != nil {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "authorization code already consumed"}, nil
	}

	user, err := s.store.GetUserByID(ctx, consumed.ApprovedUserID)
	if err != nil {
		return TokenPair{}, nil, err
	}
	if user == nil || user.Disabled {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "user account disabled or unavailable"}, nil
	}

	pair, err := s.issueMCPOAuthSession(ctx, consumed, *user, userAgent, ip)
	if err != nil {
		return TokenPair{}, nil, err
	}
	return pair, nil, nil
}

func (s *Service) validateMCPOAuthCodeGrant(
	ctx context.Context,
	clientID, code, codeVerifier, redirectURI, resource string,
) (*domain.CLIAuthRequest, *OAuthError, error) {
	clientID = strings.TrimSpace(clientID)
	code = strings.TrimSpace(code)
	codeVerifier = strings.TrimSpace(codeVerifier)
	redirectURI = strings.TrimSpace(redirectURI)
	resource = strings.TrimSpace(resource)
	if clientID == "" || code == "" || codeVerifier == "" || redirectURI == "" {
		return nil, &OAuthError{
			Code:        "invalid_request",
			Description: "client_id, code, code_verifier, and redirect_uri are required",
		}, nil
	}

	req, err := s.store.GetCLIAuthRequestByAuthCodeHash(ctx, hashSecret(code))
	if err != nil {
		return nil, nil, err
	}
	if req == nil || req.Mode() != "oauth_redirect" || req.Status != domain.CLIAuthStatusApproved {
		return nil, &OAuthError{Code: "invalid_grant", Description: "invalid, expired, or already-used authorization code"}, nil
	}
	if req.AuthCodeExpiresAt.IsZero() || s.now().After(req.AuthCodeExpiresAt) {
		return nil, &OAuthError{Code: "invalid_grant", Description: "authorization code expired"}, nil
	}
	if req.OAuthClientID != clientID || req.LoopbackURI != redirectURI {
		return nil, &OAuthError{Code: "invalid_grant", Description: "client_id or redirect_uri mismatch"}, nil
	}
	if resource != "" && NormalizeResourceURI(resource) != NormalizeResourceURI(req.OAuthResource) {
		return nil, &OAuthError{Code: "invalid_target", Description: "resource parameter does not match authorized resource"}, nil
	}
	if !VerifyPKCES256(codeVerifier, req.CodeChallenge) {
		return nil, &OAuthError{Code: "invalid_grant", Description: "invalid PKCE code_verifier"}, nil
	}
	return req, nil, nil
}

func (s *Service) issueMCPOAuthSession(
	ctx context.Context,
	consumed domain.CLIAuthRequest,
	user domain.User,
	userAgent, ip string,
) (TokenPair, error) {
	now := s.now()
	days := s.clampCLIRefreshDays(consumed.ApprovedExpiresDays)
	refreshExp := now.Add(time.Duration(days) * 24 * time.Hour)
	familyID, err := businessid.New()
	if err != nil {
		return TokenPair{}, err
	}
	rawRefresh, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, err
	}

	ua := truncateUA(userAgent)
	if ua == "" {
		ua = truncateUA(consumed.ClientName)
	}
	if ip == "" {
		ip = consumed.RequestedIP
	}

	if _, err := s.store.CreateAuthSession(ctx, domain.AuthSession{
		FamilyID:     familyID,
		UserID:       user.ID,
		TokenHash:    hashSecret(rawRefresh),
		ExpiresAt:    refreshExp,
		UserAgent:    ua,
		IP:           ip,
		CreatedAt:    now,
		SessionKind:  "mcp",
		ClientName:   consumed.ClientName,
		RoleCap:      consumed.ApprovedRole,
		Scopes:       consumed.ApprovedScopes,
		AllowedRepos: consumed.AllowedRepos,
	}); err != nil {
		return TokenPair{}, err
	}

	effRole := s.resolveEffectiveSessionRoleDynamic(ctx, user, consumed.ApprovedRole)
	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessTokenWithAudience(
		s.jwtSecret, user.ID, user.Username, string(effRole), familyID, consumed.OAuthResource, now, accessTTL,
	)
	if err != nil {
		return TokenPair{}, err
	}

	_ = s.store.TouchOAuthClient(ctx, consumed.OAuthClientID, now)
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionMCPExchanged,
		Result:        domain.AuditResultSuccess,
		ActorType:     domain.AuditActorMCP,
		ActorID:       user.ID,
		ActorName:     user.Username,
		TargetType:    "session",
		TargetID:      shortID(familyID),
		IPAddress:     ip,
		Summary:       fmt.Sprintf("Issued MCP OAuth session %s for %q (role=%s, resource=%s, ip=%s)", shortID(familyID), consumed.ClientName, effRole, consumed.OAuthResource, ip),
		SummaryKey:    "audit_summary.mcp_exchanged",
		SummaryParams: map[string]string{"family": shortID(familyID), "client": consumed.ClientName, "role": string(effRole), "resource": consumed.OAuthResource, "ip": ip},
		MetadataJSON: MarshalAuditMetadata(map[string]any{
			"client_name": consumed.ClientName,
			"client_id":   consumed.OAuthClientID,
			"role":        string(effRole),
			"resource":    consumed.OAuthResource,
		}),
	})

	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     rawRefresh,
		RefreshExpiresAt: refreshExp,
		Actor:            s.resolveActorFromUserWithScope(ctx, user, "jwt", familyID, "mcp", consumed.ApprovedRole, consumed.ApprovedScopes, consumed.AllowedRepos),
	}, nil
}

func (s *Service) clampCLIRefreshDays(days int) int {
	if days < MinCLIRefreshDays {
		return s.cliRefreshTokenDays()
	}
	if days > MaxCLIRefreshDays {
		return MaxCLIRefreshDays
	}
	return days
}

// RefreshMCPOAuthToken rotates an MCP OAuth 2.1 refresh token atomically and issues a fresh audience-bound Access JWT.
// Strictly rejects web and CLI refresh tokens without consuming them.
func (s *Service) RefreshMCPOAuthToken(
	ctx context.Context,
	refreshToken, resource, userAgent, ip string,
) (TokenPair, *OAuthError, error) {
	refreshToken = strings.TrimSpace(refreshToken)
	resource = strings.TrimSpace(resource)
	if refreshToken == "" {
		return TokenPair{}, &OAuthError{Code: "invalid_request", Description: "refresh_token is required"}, nil
	}
	if NormalizeResourceURI(resource) == "" {
		return TokenPair{}, &OAuthError{Code: "invalid_target", Description: "valid resource URI is required"}, nil
	}

	oldHash := hashSecret(refreshToken)
	// Strictly isolate MCP sessions BEFORE mutating/rotating the row.
	existing, err := s.store.FindAuthSessionByTokenHash(ctx, oldHash)
	if err != nil {
		return TokenPair{}, nil, err
	}
	if existing == nil || existing.SessionKind != "mcp" {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "invalid, expired, or revoked refresh_token"}, nil
	}

	newRaw, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, nil, err
	}
	newHash := hashSecret(newRaw)
	now := s.now()
	newExp := existing.ExpiresAt
	if newExp.IsZero() {
		newExp = now.Add(time.Duration(s.cliRefreshTokenDays()) * 24 * time.Hour)
	}

	rotated, reusedFamilyID, err := s.store.RotateAuthSession(ctx, oldHash, newHash, newExp, userAgent, ip)
	if err != nil {
		return s.handleMCPRefreshRotationError(ctx, err, reusedFamilyID, ip)
	}
	if rotated.SessionKind != "mcp" {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "invalid session kind"}, nil
	}

	user, err := s.store.GetUserByID(ctx, rotated.UserID)
	if err != nil || user == nil || user.Disabled {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "user account disabled or unavailable"}, nil
	}

	effRole := s.resolveEffectiveSessionRoleDynamic(ctx, *user, rotated.RoleCap)
	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessTokenWithAudience(
		s.jwtSecret, user.ID, user.Username, string(effRole), rotated.FamilyID, resource, now, accessTTL,
	)
	if err != nil {
		return TokenPair{}, nil, err
	}

	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     newRaw,
		RefreshExpiresAt: rotated.ExpiresAt,
		Actor:            s.resolveActorFromUserWithScope(ctx, *user, "jwt", rotated.FamilyID, "mcp", rotated.RoleCap, rotated.Scopes, rotated.AllowedRepos),
	}, nil, nil
}

func (s *Service) handleMCPRefreshRotationError(ctx context.Context, err error, reusedFamilyID, ip string) (TokenPair, *OAuthError, error) {
	if errors.Is(err, domain.ErrTokenReused) {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:      domain.AuditCategoryAuth,
			Action:        domain.AuditActionTokenReplayRevoked,
			Result:        domain.AuditResultDenied,
			ActorType:     domain.AuditActorSystem,
			TargetType:    "session",
			TargetID:      shortID(reusedFamilyID),
			IPAddress:     ip,
			Summary:       fmt.Sprintf("Revoked MCP session family %s after refresh token replay from %s", shortID(reusedFamilyID), ip),
			SummaryKey:    "audit_summary.token_replay_revoked",
			SummaryParams: map[string]string{"kind": "mcp", "family": shortID(reusedFamilyID), "ip": ip},
			MetadataJSON:  MarshalAuditMetadata(map[string]any{"session_kind": "mcp", "family_prefix": shortID(reusedFamilyID)}),
		})
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "refresh token reuse detected; session family revoked"}, nil
	}
	if errors.Is(err, domain.ErrUnauthorized) {
		return TokenPair{}, &OAuthError{Code: "invalid_grant", Description: "invalid, expired, or revoked refresh_token"}, nil
	}
	return TokenPair{}, nil, err
}
