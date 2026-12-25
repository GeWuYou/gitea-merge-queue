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

// LoginWithAdminToken validates MERGERAIL_ADMIN_TOKEN and issues a standard dual-token session.
func (s *Service) LoginWithAdminToken(ctx context.Context, token, userAgent, ip string) (TokenPair, error) {
	if !s.ValidateAdminToken(token) {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:      domain.AuditCategoryAuth,
			Action:        domain.AuditActionLoginFailed,
			Result:        domain.AuditResultFailed,
			ActorType:     domain.AuditActorSystem,
			TargetType:    "auth",
			TargetID:      "admin_token",
			IPAddress:     ip,
			Summary:       "Rejected sign-in attempt with invalid MERGERAIL_ADMIN_TOKEN",
			SummaryKey:    "audit_summary.login_failed",
			SummaryParams: map[string]string{"method": "admin_token", "reason": "invalid_token"},
			MetadataJSON:  MarshalAuditMetadata(map[string]any{"method": "admin_token", "reason": "invalid_token"}),
		})
		return TokenPair{}, domain.ErrUnauthorized
	}
	user, err := s.store.EnsureBreakGlassUser(ctx)
	if err != nil {
		return TokenPair{}, err
	}
	pair, err := s.issueDualTokenSession(ctx, user, "admin_token_login", userAgent, ip)
	if err != nil {
		return TokenPair{}, err
	}
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryAuth,
		Action:       domain.AuditActionAdminTokenLogin,
		Result:       domain.AuditResultSuccess,
		ActorType:    domain.AuditActorUser,
		ActorID:      user.ID,
		ActorName:    user.Username,
		TargetType:   "session",
		TargetID:     shortID(pair.Actor.SessionFamilyID),
		IPAddress:    ip,
		Summary:      "Signed in via MERGERAIL_ADMIN_TOKEN (dual-token session issued)",
		SummaryKey:   "audit_summary.admin_token_login",
		MetadataJSON: MarshalAuditMetadata(map[string]any{"role": user.Role, "auth_method": "admin_token"}),
	})
	return pair, nil
}

// Refresh rotates a refresh token atomically; replays revoke the whole session family.
func (s *Service) Refresh(ctx context.Context, rawRefreshToken, userAgent, ip string) (TokenPair, error) {
	rawRefreshToken = strings.TrimSpace(rawRefreshToken)
	if rawRefreshToken == "" {
		return TokenPair{}, domain.ErrUnauthorized
	}
	oldHash := hashSecret(rawRefreshToken)
	// Enforce strict web-vs-CLI session isolation: reject CLI refresh tokens on web cookie endpoint.
	if existing, findErr := s.store.FindAuthSessionByTokenHash(ctx, oldHash); findErr != nil {
		return TokenPair{}, findErr
	} else if existing != nil && existing.SessionKind != "" && existing.SessionKind != "web" {
		return TokenPair{}, domain.ErrUnauthorized
	}

	newRaw, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, err
	}
	newHash := hashSecret(newRaw)
	now := s.now()
	newExp := now.Add(s.refreshTokenTTL())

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
				Summary:       fmt.Sprintf("Revoked session family %s after refresh token replay from %s", shortID(reusedFamilyID), ip),
				SummaryKey:    "audit_summary.token_replay_revoked",
				SummaryParams: map[string]string{"kind": "web", "family": shortID(reusedFamilyID), "ip": ip},
				MetadataJSON:  MarshalAuditMetadata(map[string]any{"session_kind": "web", "family_prefix": shortID(reusedFamilyID)}),
			})
		}
		return TokenPair{}, err
	}
	if rotated.SessionKind != "" && rotated.SessionKind != "web" {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, domain.ErrUnauthorized
	}

	user, err := s.store.GetUserByID(ctx, rotated.UserID)
	if err != nil || user == nil || user.Disabled {
		_ = s.store.RevokeAuthSessionFamily(ctx, rotated.FamilyID)
		return TokenPair{}, domain.ErrUnauthorized
	}

	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessToken(s.jwtSecret, user.ID, user.Username, user.Role, rotated.FamilyID, now, accessTTL)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     newRaw,
		RefreshExpiresAt: newExp,
		Actor:            s.resolveActorFromUserWithScope(ctx, *user, "jwt", rotated.FamilyID, "web", "", nil, rotated.AllowedRepos),
	}, nil
}

// Logout revokes the session family associated with rawRefreshToken or the current actor's family.
func (s *Service) Logout(ctx context.Context, rawRefreshToken string, actor *Actor) error {
	if actor != nil && actor.SessionFamilyID != "" {
		return s.logoutByActorFamily(ctx, actor)
	}
	raw := strings.TrimSpace(rawRefreshToken)
	if raw == "" {
		return nil
	}
	return s.logoutByRefreshToken(ctx, raw, actor)
}

func (s *Service) logoutByActorFamily(ctx context.Context, actor *Actor) error {
	if err := s.store.RevokeAuthSessionFamily(ctx, actor.SessionFamilyID); err != nil {
		return err
	}
	actorType, actorID, actorName := ActorAuditIdentity(actor)
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionLogout,
		Result:        domain.AuditResultSuccess,
		ActorType:     actorType,
		ActorID:       actorID,
		ActorName:     actorName,
		TargetType:    "session",
		TargetID:      shortID(actor.SessionFamilyID),
		Summary:       fmt.Sprintf("Signed out and revoked session family %s", shortID(actor.SessionFamilyID)),
		SummaryKey:    "audit_summary.logout",
		SummaryParams: map[string]string{"family": shortID(actor.SessionFamilyID)},
		MetadataJSON:  MarshalAuditMetadata(map[string]any{"session_kind": actor.SessionKind}),
	})
	return nil
}

func (s *Service) logoutByRefreshToken(ctx context.Context, rawRefreshToken string, actor *Actor) error {
	logoutNonce, err := randomTokenString(16)
	if err != nil {
		return err
	}
	rotated, reusedFam, err := s.store.RotateAuthSession(ctx, hashSecret(rawRefreshToken), hashSecret("logout-"+logoutNonce), s.now().Add(-time.Second), "", "")
	famID, uid := reusedFam, ""
	if err == nil && rotated.FamilyID != "" {
		famID, uid = rotated.FamilyID, rotated.UserID
	}
	if famID == "" {
		return nil
	}
	if err := s.store.RevokeAuthSessionFamily(ctx, famID); err != nil {
		return err
	}
	actorType, actorID, actorName := s.resolveLogoutAuditActor(ctx, actor, uid)
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionLogout,
		Result:        domain.AuditResultSuccess,
		ActorType:     actorType,
		ActorID:       actorID,
		ActorName:     actorName,
		TargetType:    "session",
		TargetID:      shortID(famID),
		Summary:       fmt.Sprintf("Signed out and revoked session family %s", shortID(famID)),
		SummaryKey:    "audit_summary.logout",
		SummaryParams: map[string]string{"family": shortID(famID)},
	})
	return nil
}

func (s *Service) resolveLogoutAuditActor(ctx context.Context, actor *Actor, uid string) (domain.SecurityAuditActorType, string, string) {
	actorType, actorID, actorName := ActorAuditIdentity(actor)
	if actor != nil || uid == "" {
		return actorType, actorID, actorName
	}
	actorType, actorID = domain.AuditActorUser, uid
	if u, err := s.store.GetUserByID(ctx, uid); err == nil && u != nil {
		actorName = u.Username
	}
	return actorType, actorID, actorName
}

func (s *Service) issueDualTokenSession(ctx context.Context, user domain.User, authMethod, userAgent, ip string) (TokenPair, error) {
	now := s.now()
	familyID, err := businessid.New()
	if err != nil {
		return TokenPair{}, err
	}
	rawRefresh, err := randomTokenString(32)
	if err != nil {
		return TokenPair{}, err
	}
	refreshExp := now.Add(s.refreshTokenTTL())
	if _, err := s.store.CreateAuthSession(ctx, domain.AuthSession{
		FamilyID:    familyID,
		UserID:      user.ID,
		TokenHash:   hashSecret(rawRefresh),
		ExpiresAt:   refreshExp,
		UserAgent:   truncateUA(userAgent),
		IP:          ip,
		CreatedAt:   now,
		SessionKind: "web",
	}); err != nil {
		return TokenPair{}, err
	}
	accessTTL := s.accessTokenTTL()
	accessJWT, err := IssueAccessToken(s.jwtSecret, user.ID, user.Username, user.Role, familyID, now, accessTTL)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:      accessJWT,
		ExpiresInSec:     int(accessTTL.Seconds()),
		RefreshToken:     rawRefresh,
		RefreshExpiresAt: refreshExp,
		Actor:            s.resolveActorFromUserWithCap(ctx, user, authMethod, familyID, "web", "", nil),
	}, nil
}
