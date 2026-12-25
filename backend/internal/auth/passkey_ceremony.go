package auth

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// BeginPasskeyRegistration creates a WebAuthn discoverable credential registration ceremony for the interactive caller.
func (s *Service) BeginPasskeyRegistration(ctx context.Context, actor Actor, r *http.Request) (string, any, error) {
	if err := s.validatePasskeyRegistrationActor(actor); err != nil {
		return "", nil, err
	}
	user, err := s.store.GetUserByID(ctx, actor.UserID)
	if err != nil || user == nil || user.Disabled {
		return "", nil, domain.ErrUnauthorized
	}

	creds, exclusions, err := s.loadUserWebAuthnCredentials(ctx, user.ID)
	if err != nil {
		return "", nil, err
	}

	rpID, rpOrigins, err := s.resolveWebAuthnRP(r)
	if err != nil {
		return "", nil, err
	}
	wa, err := s.newWebAuthn(rpID, rpOrigins)
	if err != nil {
		return "", nil, err
	}

	wu := webauthnUser{user: *user, credentials: creds}
	regOpts := []webauthn.RegistrationOption{
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationPreferred,
		}),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
	}
	if len(exclusions) > 0 {
		regOpts = append(regOpts, webauthn.WithExclusions(exclusions))
	}

	creation, session, err := wa.BeginRegistration(wu, regOpts...)
	if err != nil {
		return "", nil, err
	}
	challengeID, err := randomTokenString(24)
	if err != nil {
		return "", nil, err
	}
	now := s.now()
	s.passkeys.Put(challengeID, passkeyChallengeEntry{
		kind:      passkeyKindRegister,
		userID:    user.ID,
		session:   session,
		rpID:      rpID,
		rpOrigins: rpOrigins,
		expiresAt: now.Add(passkeyChallengeTTL),
	}, now)

	return challengeID, creation.Response, nil
}

// FinishPasskeyRegistration verifies the WebAuthn attestation response and stores the new passkey for the caller.
func (s *Service) FinishPasskeyRegistration(
	ctx context.Context,
	actor Actor,
	challengeID, name string,
	rawCredJSON []byte,
) (domain.PasskeyCredential, error) {
	if err := s.validatePasskeyRegistrationActor(actor); err != nil {
		return domain.PasskeyCredential{}, err
	}

	name, err := normalizePasskeyName(name)
	if err != nil {
		return domain.PasskeyCredential{}, err
	}

	ent, ok := s.passkeys.Take(strings.TrimSpace(challengeID), passkeyKindRegister, s.now())
	if !ok || ent.userID != actor.UserID {
		return domain.PasskeyCredential{}, fmt.Errorf("%w: registration challenge expired or invalid", domain.ErrUnauthorized)
	}

	user, err := s.store.GetUserByID(ctx, actor.UserID)
	if err != nil || user == nil || user.Disabled {
		return domain.PasskeyCredential{}, domain.ErrUnauthorized
	}
	creds, _, err := s.loadUserWebAuthnCredentials(ctx, user.ID)
	if err != nil {
		return domain.PasskeyCredential{}, err
	}

	parsed, err := protocol.ParseCredentialCreationResponseBytes(rawCredJSON)
	if err != nil {
		return domain.PasskeyCredential{}, fmt.Errorf("%w: invalid passkey registration payload", domain.ErrInvalidPolicy)
	}
	wa, err := s.newWebAuthn(ent.rpID, ent.rpOrigins)
	if err != nil {
		return domain.PasskeyCredential{}, err
	}
	cred, err := wa.CreateCredential(webauthnUser{user: *user, credentials: creds}, *ent.session, parsed)
	if err != nil {
		s.logWarn("passkey registration verification failed", "username", user.Username, "error", err.Error())
		return domain.PasskeyCredential{}, fmt.Errorf("%w: passkey verification failed", domain.ErrInvalidPolicy)
	}

	return s.persistRegisteredPasskey(ctx, *user, name, cred)
}

func (s *Service) validatePasskeyRegistrationActor(actor Actor) error {
	if !s.PasskeyEnabled() {
		return fmt.Errorf("%w: passkey authentication is disabled", domain.ErrForbidden)
	}
	if IsNonInteractiveActor(&actor) {
		return fmt.Errorf("%w: passkeys can only be registered from an interactive browser session", domain.ErrForbidden)
	}
	if strings.TrimSpace(actor.UserID) == "" {
		return domain.ErrUnauthorized
	}
	return nil
}

func normalizePasskeyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return defaultPasskeyLabelName, nil
	}
	if len(name) > 80 {
		return "", fmt.Errorf("%w: passkey name must be 1..80 chars", domain.ErrInvalidPolicy)
	}
	return name, nil
}

func (s *Service) persistRegisteredPasskey(
	ctx context.Context,
	user domain.User,
	name string,
	cred *webauthn.Credential,
) (domain.PasskeyCredential, error) {
	credID := base64.RawURLEncoding.EncodeToString(cred.ID)
	credJSONBytes, err := json.Marshal(cred)
	if err != nil {
		return domain.PasskeyCredential{}, err
	}
	transports := make([]string, 0, len(cred.Transport))
	for _, tr := range cred.Transport {
		if trimmed := strings.TrimSpace(string(tr)); trimmed != "" {
			transports = append(transports, trimmed)
		}
	}

	created, err := s.store.CreatePasskey(ctx, domain.PasskeyCredential{
		UserID:          user.ID,
		Username:        user.Username,
		Name:            name,
		CredentialID:    credID,
		PublicKey:       cred.PublicKey,
		AttestationType: cred.AttestationType,
		AAGUID:          hex.EncodeToString(cred.Authenticator.AAGUID),
		SignCount:       cred.Authenticator.SignCount,
		Transports:      transports,
		BackupEligible:  cred.Flags.BackupEligible,
		BackupState:     cred.Flags.BackupState,
		CloneWarning:    cred.Authenticator.CloneWarning,
		CredentialJSON:  string(credJSONBytes),
		CreatedAt:       s.now(),
	})
	if err != nil {
		return domain.PasskeyCredential{}, err
	}

	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionPasskeyRegistered,
		Result:        domain.AuditResultSuccess,
		ActorType:     domain.AuditActorUser,
		ActorID:       user.ID,
		ActorName:     user.Username,
		TargetType:    "passkey",
		TargetID:      created.ID,
		Summary:       fmt.Sprintf("Registered passkey %q", created.Name),
		SummaryKey:    "audit_summary.passkey_registered",
		SummaryParams: map[string]string{"name": created.Name},
		MetadataJSON:  MarshalAuditMetadata(map[string]any{"passkey_id": created.ID, "name": created.Name, "transports": created.Transports}),
	})
	return created, nil
}

// BeginPasskeyLogin creates a discoverable (usernameless) WebAuthn login challenge.
func (s *Service) BeginPasskeyLogin(r *http.Request) (string, any, error) {
	if !s.PasskeyEnabled() {
		return "", nil, fmt.Errorf("%w: passkey authentication is disabled", domain.ErrForbidden)
	}
	rpID, rpOrigins, err := s.resolveWebAuthnRP(r)
	if err != nil {
		return "", nil, err
	}
	wa, err := s.newWebAuthn(rpID, rpOrigins)
	if err != nil {
		return "", nil, err
	}
	assertion, session, err := wa.BeginDiscoverableLogin(
		webauthn.WithUserVerification(protocol.VerificationPreferred),
	)
	if err != nil {
		return "", nil, err
	}
	challengeID, err := randomTokenString(24)
	if err != nil {
		return "", nil, err
	}
	now := s.now()
	s.passkeys.Put(challengeID, passkeyChallengeEntry{
		kind:      passkeyKindLogin,
		session:   session,
		rpID:      rpID,
		rpOrigins: rpOrigins,
		expiresAt: now.Add(passkeyChallengeTTL),
	}, now)
	return challengeID, assertion.Response, nil
}

// FinishPasskeyLogin verifies a discoverable WebAuthn assertion and issues a standard dual-token session.
func (s *Service) FinishPasskeyLogin(
	ctx context.Context,
	challengeID string,
	rawCredJSON []byte,
	userAgent, ip string,
) (TokenPair, error) {
	if !s.PasskeyEnabled() {
		return TokenPair{}, fmt.Errorf("%w: passkey authentication is disabled", domain.ErrForbidden)
	}
	ent, ok := s.passkeys.Take(strings.TrimSpace(challengeID), passkeyKindLogin, s.now())
	if !ok {
		s.auditPasskeyLoginFailure(ctx, ip, "challenge", "Rejected passkey sign-in: challenge expired or invalid", "invalid_challenge")
		return TokenPair{}, domain.ErrUnauthorized
	}

	parsed, err := protocol.ParseCredentialRequestResponseBytes(rawCredJSON)
	if err != nil {
		return TokenPair{}, domain.ErrUnauthorized
	}
	wa, err := s.newWebAuthn(ent.rpID, ent.rpOrigins)
	if err != nil {
		return TokenPair{}, err
	}

	var matchedUser *domain.User
	var matchedPK *domain.PasskeyCredential
	discoverableHandler := func(rawID, userHandle []byte) (webauthn.User, error) {
		wu, u, pk, lookupErr := s.lookupDiscoverablePasskeyUser(ctx, rawID, userHandle)
		if lookupErr != nil {
			return nil, lookupErr
		}
		matchedUser = u
		matchedPK = pk
		return wu, nil
	}

	_, verifiedCred, err := wa.ValidatePasskeyLogin(discoverableHandler, *ent.session, parsed)
	if err != nil || matchedUser == nil || matchedPK == nil {
		if err != nil {
			s.logWarn("passkey login verification failed", "error", err.Error())
		}
		s.auditPasskeyLoginFailure(ctx, ip, "", "Passkey sign-in assertion verification failed", "assertion_failed")
		return TokenPair{}, domain.ErrUnauthorized
	}

	now := s.now()
	s.recordPasskeyLoginUsage(ctx, *matchedUser, *matchedPK, verifiedCred, ip, now)
	_ = s.store.TouchUserLastLogin(ctx, matchedUser.ID, now)

	pair, err := s.issueDualTokenSession(ctx, *matchedUser, "passkey", userAgent, ip)
	if err != nil {
		return TokenPair{}, err
	}
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionPasskeyLogin,
		Result:        domain.AuditResultSuccess,
		ActorType:     domain.AuditActorUser,
		ActorID:       matchedUser.ID,
		ActorName:     matchedUser.Username,
		TargetType:    "passkey",
		TargetID:      matchedPK.ID,
		IPAddress:     ip,
		Summary:       fmt.Sprintf("Signed in via Passkey %q (%s)", matchedPK.Name, matchedUser.Role),
		SummaryKey:    "audit_summary.passkey_login",
		SummaryParams: map[string]string{"name": matchedPK.Name, "role": matchedUser.Role},
		MetadataJSON:  MarshalAuditMetadata(map[string]any{"passkey_id": matchedPK.ID, "name": matchedPK.Name, "role": matchedUser.Role}),
	})
	return pair, nil
}

func (s *Service) lookupDiscoverablePasskeyUser(
	ctx context.Context,
	rawID, userHandle []byte,
) (webauthn.User, *domain.User, *domain.PasskeyCredential, error) {
	credID := base64.RawURLEncoding.EncodeToString(rawID)
	pk, err := s.store.GetPasskeyByCredentialID(ctx, credID)
	if err != nil || pk == nil {
		return nil, nil, nil, domain.ErrUnauthorized
	}
	if len(userHandle) > 0 && subtle.ConstantTimeCompare(userHandle, passkeyUserHandle(pk.UserID)) != 1 {
		return nil, nil, nil, domain.ErrUnauthorized
	}
	u, err := s.store.GetUserByID(ctx, pk.UserID)
	if err != nil || u == nil || u.Disabled {
		return nil, nil, nil, domain.ErrUnauthorized
	}
	creds, _, err := s.loadUserWebAuthnCredentials(ctx, u.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	return webauthnUser{user: *u, credentials: creds}, u, pk, nil
}

func (s *Service) recordPasskeyLoginUsage(
	ctx context.Context,
	user domain.User,
	pk domain.PasskeyCredential,
	verifiedCred *webauthn.Credential,
	ip string,
	now time.Time,
) {
	if verifiedCred == nil {
		return
	}
	credJSONBytes, mErr := json.Marshal(verifiedCred)
	credJSON := pk.CredentialJSON
	if mErr == nil {
		credJSON = string(credJSONBytes)
	}
	_ = s.store.UpdatePasskeyUsage(
		ctx,
		pk.ID,
		verifiedCred.Authenticator.SignCount,
		verifiedCred.Flags.BackupEligible,
		verifiedCred.Flags.BackupState,
		verifiedCred.Authenticator.CloneWarning,
		credJSON,
		now,
	)
	if !verifiedCred.Authenticator.CloneWarning {
		return
	}
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionPasskeyCloneWarning,
		Result:        domain.AuditResultSuccess,
		ActorType:     domain.AuditActorSystem,
		ActorID:       user.ID,
		ActorName:     user.Username,
		TargetType:    "passkey",
		TargetID:      pk.ID,
		IPAddress:     ip,
		Summary:       fmt.Sprintf("Passkey %q triggered authenticator clone warning during sign-in", pk.Name),
		SummaryKey:    "audit_summary.passkey_clone_warning",
		SummaryParams: map[string]string{"name": pk.Name},
		MetadataJSON:  MarshalAuditMetadata(map[string]any{"passkey_id": pk.ID, "name": pk.Name, "sign_count": verifiedCred.Authenticator.SignCount, "clone_warning": true}),
	})
}

func (s *Service) auditPasskeyLoginFailure(ctx context.Context, ip, targetID, summary, reason string) {
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionLoginFailed,
		Result:        domain.AuditResultFailed,
		ActorType:     domain.AuditActorSystem,
		TargetType:    "passkey",
		TargetID:      targetID,
		IPAddress:     ip,
		Summary:       summary,
		SummaryKey:    "audit_summary.login_failed",
		SummaryParams: map[string]string{"method": "passkey", "reason": reason},
		MetadataJSON:  MarshalAuditMetadata(map[string]any{"method": "passkey", "reason": reason}),
	})
}
