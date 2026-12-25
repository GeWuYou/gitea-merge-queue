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

// ExchangeCLIAuthCode exchanges a one-time loopback authorization code and PKCE verifier for a CLI dual-token session.
func (s *Service) ExchangeCLIAuthCode(ctx context.Context, code, codeVerifier, userAgent, ip string) (TokenPair, error) {
	code = strings.TrimSpace(code)
	codeVerifier = strings.TrimSpace(codeVerifier)
	if code == "" || codeVerifier == "" {
		return TokenPair{}, domain.ErrUnauthorized
	}
	req, err := s.store.GetCLIAuthRequestByAuthCodeHash(ctx, hashSecret(code))
	if err != nil {
		return TokenPair{}, err
	}
	if req == nil || req.Mode() != "loopback" || req.Status != domain.CLIAuthStatusApproved {
		return TokenPair{}, domain.ErrUnauthorized
	}
	now := s.now()
	if req.AuthCodeExpiresAt.IsZero() || now.After(req.AuthCodeExpiresAt) {
		return TokenPair{}, domain.ErrUnauthorized
	}
	if !VerifyPKCES256(codeVerifier, req.CodeChallenge) {
		return TokenPair{}, domain.ErrUnauthorized
	}
	consumed, err := s.store.ConsumeCLIAuthRequest(ctx, req.ID)
	if err != nil {
		return TokenPair{}, domain.ErrUnauthorized
	}
	return s.issueCLISessionFromRequest(ctx, consumed, userAgent, ip)
}

// PollCLIAuth checks the status of a device-mode authorization request and issues tokens once approved.
func (s *Service) PollCLIAuth(ctx context.Context, deviceCode, codeVerifier, userAgent, ip string) (CLIAuthPollResult, error) {
	deviceCode = strings.TrimSpace(deviceCode)
	codeVerifier = strings.TrimSpace(codeVerifier)
	if deviceCode == "" || codeVerifier == "" {
		return CLIAuthPollResult{}, domain.ErrUnauthorized
	}
	req, err := s.store.GetCLIAuthRequestByDeviceHash(ctx, hashSecret(deviceCode))
	if err != nil {
		return CLIAuthPollResult{}, err
	}
	if req == nil || req.Mode() != "device" {
		return CLIAuthPollResult{}, domain.ErrUnauthorized
	}
	if !VerifyPKCES256(codeVerifier, req.CodeChallenge) {
		return CLIAuthPollResult{}, domain.ErrUnauthorized
	}

	now := s.now()
	switch req.Status {
	case domain.CLIAuthStatusDenied:
		return CLIAuthPollResult{Status: "access_denied"}, nil
	case domain.CLIAuthStatusExpired, domain.CLIAuthStatusConsumed:
		return CLIAuthPollResult{Status: "expired_token"}, nil
	case domain.CLIAuthStatusPending:
		if now.After(req.ExpiresAt) {
			return CLIAuthPollResult{Status: "expired_token"}, nil
		}
		return CLIAuthPollResult{
			Status:          "authorization_pending",
			PollIntervalSec: CLIAuthPollIntervalSec,
		}, nil
	case domain.CLIAuthStatusApproved:
		deadline := req.ExpiresAt
		if !req.AuthCodeExpiresAt.IsZero() && req.AuthCodeExpiresAt.After(deadline) {
			deadline = req.AuthCodeExpiresAt
		}
		if now.After(deadline) {
			return CLIAuthPollResult{Status: "expired_token"}, nil
		}
		consumed, cErr := s.store.ConsumeCLIAuthRequest(ctx, req.ID)
		if cErr != nil {
			return CLIAuthPollResult{Status: "expired_token"}, nil //nolint:nilerr // OAuth device poll reports already-consumed/expired request via status payload
		}
		pair, issErr := s.issueCLISessionFromRequest(ctx, consumed, userAgent, ip)
		if issErr != nil {
			return CLIAuthPollResult{}, issErr
		}
		return CLIAuthPollResult{
			Status: "approved",
			Token:  &pair,
		}, nil
	default:
		return CLIAuthPollResult{Status: "expired_token"}, nil
	}
}

// RefreshCLI rotates a CLI refresh token atomically, strictly rejecting non-CLI (web) refresh tokens.
func (s *Service) RefreshCLI(ctx context.Context, rawRefreshToken, userAgent, ip string) (TokenPair, error) {
	rawRefreshToken = strings.TrimSpace(rawRefreshToken)
	if rawRefreshToken == "" {
		return TokenPair{}, domain.ErrUnauthorized
	}
	oldHash := hashSecret(rawRefreshToken)

	// Enforce strict web-vs-CLI session isolation BEFORE mutating/rotating the row.
	existing, err := s.store.FindAuthSessionByTokenHash(ctx, oldHash)
	if err != nil {
		return TokenPair{}, err
	}
	if existing == nil || existing.SessionKind != "cli" {
		return TokenPair{}, domain.ErrUnauthorized
	}

	newRaw, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, err
	}
	newHash := hashSecret(newRaw)
	now := s.now()
	// Preserve the approved refresh expiry bound (never extend beyond the granted lifetime).
	newExp := existing.ExpiresAt
	if newExp.IsZero() {
		newExp = now.Add(time.Duration(s.cliRefreshTokenDays()) * 24 * time.Hour)
	}

	rotated, reusedFamilyID, err := s.store.RotateAuthSession(ctx, oldHash, newHash, newExp, userAgent, ip)
	if err != nil {
		if errors.Is(err, domain.ErrTokenReused) {
			s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
				Category:      domain.AuditCategoryAuth,
				Action:        domain.AuditActionTokenReplayRevoked,
				Result:        domain.AuditResultDenied,
				ActorType:     domain.AuditActorSystem,
				TargetType:    "session",
				TargetID:      shortID(reusedFamilyID),
				IPAddress:     ip,
				Summary:       fmt.Sprintf("Revoked CLI session family %s after refresh token replay from %s", shortID(reusedFamilyID), ip),
				SummaryKey:    "audit_summary.token_replay_revoked",
				SummaryParams: map[string]string{"kind": "cli", "family": shortID(reusedFamilyID), "ip": ip},
				MetadataJSON:  MarshalAuditMetadata(map[string]any{"session_kind": "cli", "family_prefix": shortID(reusedFamilyID)}),
			})
		}
		return TokenPair{}, err
	}
	if rotated.SessionKind != "cli" {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, domain.ErrUnauthorized
	}

	user, err := s.store.GetUserByID(ctx, rotated.UserID)
	if err != nil || user == nil || user.Disabled {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, domain.ErrUnauthorized
	}

	effRole := s.resolveEffectiveSessionRoleDynamic(ctx, *user, rotated.RoleCap)
	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessToken(s.jwtSecret, user.ID, user.Username, string(effRole), rotated.FamilyID, now, accessTTL)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     newRaw,
		RefreshExpiresAt: rotated.ExpiresAt,
		Actor:            s.resolveActorFromUserWithScope(ctx, *user, "jwt", rotated.FamilyID, "cli", rotated.RoleCap, rotated.Scopes, rotated.AllowedRepos),
	}, nil
}

func (s *Service) issueCLISessionFromRequest(ctx context.Context, req domain.CLIAuthRequest, userAgent, ip string) (TokenPair, error) {
	user, err := s.store.GetUserByID(ctx, req.ApprovedUserID)
	if err != nil {
		return TokenPair{}, err
	}
	if user == nil || user.Disabled {
		return TokenPair{}, domain.ErrUnauthorized
	}

	now := s.now()
	days := s.clampCLIRefreshDays(req.ApprovedExpiresDays)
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
		ua = truncateUA(req.ClientName)
	}
	if ip == "" {
		ip = req.RequestedIP
	}

	if _, err := s.store.CreateAuthSession(ctx, domain.AuthSession{
		FamilyID:     familyID,
		UserID:       user.ID,
		TokenHash:    hashSecret(rawRefresh),
		ExpiresAt:    refreshExp,
		UserAgent:    ua,
		IP:           ip,
		CreatedAt:    now,
		SessionKind:  "cli",
		ClientName:   req.ClientName,
		RoleCap:      req.ApprovedRole,
		Scopes:       req.ApprovedScopes,
		AllowedRepos: req.AllowedRepos,
	}); err != nil {
		return TokenPair{}, err
	}

	effRole := s.resolveEffectiveSessionRoleDynamic(ctx, *user, req.ApprovedRole)
	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessToken(s.jwtSecret, user.ID, user.Username, string(effRole), familyID, now, accessTTL)
	if err != nil {
		return TokenPair{}, err
	}

	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionCLIExchanged,
		Result:        domain.AuditResultSuccess,
		ActorType:     domain.AuditActorCLI,
		ActorID:       user.ID,
		ActorName:     user.Username,
		TargetType:    "session",
		TargetID:      shortID(familyID),
		IPAddress:     ip,
		Summary:       fmt.Sprintf("Issued CLI session %s for %q (mode=%s, role=%s, ip=%s)", shortID(familyID), req.ClientName, req.Mode(), effRole, ip),
		SummaryKey:    "audit_summary.cli_exchanged",
		SummaryParams: map[string]string{"family": shortID(familyID), "client": req.ClientName, "mode": req.Mode(), "role": string(effRole), "ip": ip},
		MetadataJSON: MarshalAuditMetadata(map[string]any{
			"client_name": req.ClientName,
			"mode":        req.Mode(),
			"role":        string(effRole),
			"ttl_days":    days,
		}),
	})

	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     rawRefresh,
		RefreshExpiresAt: refreshExp,
		Actor:            s.resolveActorFromUserWithScope(ctx, *user, "jwt", familyID, "cli", req.ApprovedRole, req.ApprovedScopes, req.AllowedRepos),
	}, nil
}

func resolveEffectiveSessionRole(u domain.User, roleCap string) Role {
	effRole := Role(u.Role)
	if !IsValidRole(u.Role) {
		effRole = RoleViewer
	}
	if roleCap != "" && IsValidRole(roleCap) {
		effRole = minRole(Role(roleCap), effRole)
	}
	return effRole
}

func actorFromUserWithCap(u domain.User, authMethod, familyID, sessionKind, roleCap string, scopes []string) Actor {
	effRole := resolveEffectiveSessionRole(u, roleCap)
	caps := ResolveEffectiveCapabilities(effRole, scopes)
	return Actor{
		UserID:          u.ID,
		Username:        u.Username,
		DisplayName:     u.DisplayName,
		AvatarURL:       u.AvatarURL,
		Role:            effRole,
		AuthMethod:      authMethod,
		SessionFamilyID: familyID,
		SessionKind:     sessionKind,
		Scopes:          caps,
		Capabilities:    caps,
	}
}
