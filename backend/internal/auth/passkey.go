package auth

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	passkeyChallengeTTL     = 5 * time.Minute
	maxPasskeyChallenges    = 2048
	passkeyKindRegister     = "register"
	passkeyKindLogin        = "login"
	defaultWebAuthnRPName   = "MergeRail"
	defaultPasskeyLabelName = "Passkey"
)

type passkeyChallengeEntry struct {
	kind      string
	userID    int64
	session   *webauthn.SessionData
	rpID      string
	rpOrigins []string
	expiresAt time.Time
}

type passkeyChallengeStore struct {
	mu      sync.Mutex
	entries map[string]passkeyChallengeEntry
}

func newPasskeyChallengeStore() *passkeyChallengeStore {
	return &passkeyChallengeStore{
		entries: make(map[string]passkeyChallengeEntry),
	}
}

func (cs *passkeyChallengeStore) Put(id string, entry passkeyChallengeEntry, now time.Time) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if len(cs.entries) >= maxPasskeyChallenges {
		for k, v := range cs.entries {
			if !v.expiresAt.After(now) {
				delete(cs.entries, k)
			}
		}
		// If still full, evict arbitrary oldest-style entries to bound memory.
		for k := range cs.entries {
			if len(cs.entries) < maxPasskeyChallenges {
				break
			}
			delete(cs.entries, k)
		}
	}
	cs.entries[id] = entry
}

// Take retrieves and deletes a challenge atomically so every ceremony challenge is strictly single-use.
func (cs *passkeyChallengeStore) Take(id, expectedKind string, now time.Time) (passkeyChallengeEntry, bool) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	ent, ok := cs.entries[id]
	if !ok {
		return passkeyChallengeEntry{}, false
	}
	delete(cs.entries, id)
	if ent.kind != expectedKind || !ent.expiresAt.After(now) {
		return passkeyChallengeEntry{}, false
	}
	return ent, true
}

// PasskeyEnabled reports whether WebAuthn / Passkey authentication is enabled on this server.
func (s *Service) PasskeyEnabled() bool {
	if s == nil {
		return false
	}
	if cfg, ok := s.currentSettings(); ok {
		return cfg.WebAuthnEnabled
	}
	if s.opts.WebAuthnEnabled != nil && !*s.opts.WebAuthnEnabled {
		return false
	}
	return true
}

// PasskeyAvailable reports whether passkey login is enabled and at least one active user passkey exists.
func (s *Service) PasskeyAvailable(ctx context.Context) bool {
	if !s.PasskeyEnabled() || s.store == nil {
		return false
	}
	cnt, err := s.store.CountPasskeys(ctx)
	return err == nil && cnt > 0
}

type webauthnUser struct {
	user        domain.User
	credentials []webauthn.Credential
}

func passkeyUserHandle(userID int64) []byte {
	return []byte(fmt.Sprintf("mr:uid:%d", userID))
}

func (u webauthnUser) WebAuthnID() []byte {
	return passkeyUserHandle(u.user.ID)
}

func (u webauthnUser) WebAuthnName() string {
	return u.user.Username
}

func (u webauthnUser) WebAuthnDisplayName() string {
	if strings.TrimSpace(u.user.DisplayName) != "" {
		return u.user.DisplayName
	}
	return u.user.Username
}

func (u webauthnUser) WebAuthnCredentials() []webauthn.Credential {
	return u.credentials
}

func (s *Service) resolveWebAuthnRP(r *http.Request) (string, []string, error) {
	rpID := strings.TrimSpace(s.opts.WebAuthnRPID)
	if rpID == "" && s.opts.PublicURL != "" {
		if u, err := url.Parse(s.opts.PublicURL); err == nil && u.Hostname() != "" {
			rpID = strings.ToLower(u.Hostname())
		}
	}
	if rpID == "" {
		for _, raw := range s.opts.WebAuthnRPOrigins {
			if u, err := url.Parse(strings.TrimSpace(raw)); err == nil && u.Hostname() != "" {
				rpID = strings.ToLower(u.Hostname())
				break
			}
		}
	}
	if rpID == "" {
		for _, raw := range s.opts.TrustedOrigins {
			if u, err := url.Parse(strings.TrimSpace(raw)); err == nil && u.Hostname() != "" {
				rpID = strings.ToLower(u.Hostname())
				break
			}
		}
	}
	if rpID == "" && r != nil && strings.TrimSpace(r.Host) != "" {
		host := strings.TrimSpace(r.Host)
		if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
			rpID = strings.ToLower(h)
		} else {
			rpID = strings.ToLower(strings.Trim(host, "[]"))
		}
	}
	if rpID == "" {
		return "", nil, fmt.Errorf("%w: unable to determine WebAuthn RP ID (configure MERGERAIL_PUBLIC_URL or MERGERAIL_WEBAUTHN_RP_ID)", domain.ErrInvalidPolicy)
	}

	seen := make(map[string]bool)
	origins := make([]string, 0, 4)
	addOrigin := func(raw string) {
		norm := normalizeOrigin(raw)
		if norm != "" && !seen[norm] {
			seen[norm] = true
			origins = append(origins, norm)
		}
	}
	for _, o := range s.opts.WebAuthnRPOrigins {
		addOrigin(o)
	}
	if s.opts.PublicURL != "" {
		addOrigin(s.opts.PublicURL)
	}
	for _, o := range s.opts.TrustedOrigins {
		addOrigin(o)
	}
	if r != nil && strings.TrimSpace(r.Host) != "" && s.CheckTrustedOrigin(r) {
		if reqOrigin := strings.TrimSpace(r.Header.Get("Origin")); reqOrigin != "" {
			addOrigin(reqOrigin)
		}
		scheme := "http"
		if IsRequestHTTPS(r) {
			scheme = "https"
		}
		addOrigin(scheme + "://" + r.Host)
	}
	if len(origins) == 0 {
		addOrigin("https://" + rpID)
	}
	return rpID, origins, nil
}

func (s *Service) newWebAuthn(rpID string, rpOrigins []string) (*webauthn.WebAuthn, error) {
	rpName := strings.TrimSpace(s.opts.WebAuthnRPName)
	if rpName == "" {
		rpName = defaultWebAuthnRPName
	}
	return webauthn.New(&webauthn.Config{
		RPDisplayName: rpName,
		RPID:          rpID,
		RPOrigins:     rpOrigins,
	})
}

// BeginPasskeyRegistration creates a WebAuthn discoverable credential registration ceremony for the interactive caller.
func (s *Service) BeginPasskeyRegistration(ctx context.Context, actor Actor, r *http.Request) (string, any, error) {
	if !s.PasskeyEnabled() {
		return "", nil, fmt.Errorf("%w: passkey authentication is disabled", domain.ErrForbidden)
	}
	if actor.AuthMethod == "api_token" {
		return "", nil, fmt.Errorf("%w: API tokens cannot register passkeys", domain.ErrForbidden)
	}
	if actor.UserID <= 0 {
		return "", nil, domain.ErrUnauthorized
	}
	user, err := s.store.GetUserByID(ctx, actor.UserID)
	if err != nil || user == nil || user.Disabled {
		return "", nil, domain.ErrUnauthorized
	}

	existing, err := s.store.ListPasskeys(ctx, user.ID)
	if err != nil {
		return "", nil, err
	}
	creds := make([]webauthn.Credential, 0, len(existing))
	exclusions := make([]protocol.CredentialDescriptor, 0, len(existing))
	for _, pk := range existing {
		wc, ok := decodeWebAuthnCredential(pk)
		if !ok {
			continue
		}
		creds = append(creds, wc)
		exclusions = append(exclusions, protocol.CredentialDescriptor{
			Type:         protocol.PublicKeyCredentialType,
			CredentialID: wc.ID,
			Transport:    wc.Transport,
		})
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
	if !s.PasskeyEnabled() {
		return domain.PasskeyCredential{}, fmt.Errorf("%w: passkey authentication is disabled", domain.ErrForbidden)
	}
	if actor.AuthMethod == "api_token" {
		return domain.PasskeyCredential{}, fmt.Errorf("%w: API tokens cannot register passkeys", domain.ErrForbidden)
	}
	if actor.UserID <= 0 {
		return domain.PasskeyCredential{}, domain.ErrUnauthorized
	}

	name = strings.TrimSpace(name)
	if name == "" {
		name = defaultPasskeyLabelName
	}
	if len(name) > 80 {
		return domain.PasskeyCredential{}, fmt.Errorf("%w: passkey name must be 1..80 chars", domain.ErrInvalidPolicy)
	}

	ent, ok := s.passkeys.Take(strings.TrimSpace(challengeID), passkeyKindRegister, s.now())
	if !ok || ent.userID != actor.UserID {
		return domain.PasskeyCredential{}, fmt.Errorf("%w: registration challenge expired or invalid", domain.ErrUnauthorized)
	}

	user, err := s.store.GetUserByID(ctx, actor.UserID)
	if err != nil || user == nil || user.Disabled {
		return domain.PasskeyCredential{}, domain.ErrUnauthorized
	}
	existing, err := s.store.ListPasskeys(ctx, user.ID)
	if err != nil {
		return domain.PasskeyCredential{}, err
	}
	creds := make([]webauthn.Credential, 0, len(existing))
	for _, pk := range existing {
		if wc, decOK := decodeWebAuthnCredential(pk); decOK {
			creds = append(creds, wc)
		}
	}

	parsed, err := protocol.ParseCredentialCreationResponseBytes(rawCredJSON)
	if err != nil {
		return domain.PasskeyCredential{}, fmt.Errorf("%w: invalid passkey registration payload", domain.ErrInvalidPolicy)
	}
	wa, err := s.newWebAuthn(ent.rpID, ent.rpOrigins)
	if err != nil {
		return domain.PasskeyCredential{}, err
	}
	wu := webauthnUser{user: *user, credentials: creds}
	cred, err := wa.CreateCredential(wu, *ent.session, parsed)
	if err != nil {
		s.logWarn("passkey registration verification failed", "username", user.Username, "error", err.Error())
		return domain.PasskeyCredential{}, fmt.Errorf("%w: passkey verification failed", domain.ErrInvalidPolicy)
	}

	credID := base64.RawURLEncoding.EncodeToString(cred.ID)
	credJSONBytes, err := json.Marshal(cred)
	if err != nil {
		return domain.PasskeyCredential{}, err
	}
	transports := make([]string, 0, len(cred.Transport))
	for _, tr := range cred.Transport {
		if s := strings.TrimSpace(string(tr)); s != "" {
			transports = append(transports, s)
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
		Category:     domain.AuditCategoryAuth,
		Action:       domain.AuditActionPasskeyRegistered,
		Result:       domain.AuditResultSuccess,
		ActorType:    domain.AuditActorUser,
		ActorID:      strconv.FormatInt(user.ID, 10),
		ActorName:    user.Username,
		TargetType:   "passkey",
		TargetID:     strconv.FormatInt(created.ID, 10),
		Summary:      fmt.Sprintf("Registered passkey %q", created.Name),
		MetadataJSON: MarshalAuditMetadata(map[string]any{"passkey_id": created.ID, "name": created.Name, "transports": created.Transports}),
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
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:     domain.AuditCategoryAuth,
			Action:       domain.AuditActionLoginFailed,
			Result:       domain.AuditResultFailed,
			ActorType:    domain.AuditActorSystem,
			TargetType:   "passkey",
			TargetID:     "challenge",
			IPAddress:    ip,
			Summary:      "Rejected passkey sign-in: challenge expired or invalid",
			MetadataJSON: MarshalAuditMetadata(map[string]any{"method": "passkey", "reason": "invalid_challenge"}),
		})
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
		credID := base64.RawURLEncoding.EncodeToString(rawID)
		pk, err := s.store.GetPasskeyByCredentialID(ctx, credID)
		if err != nil || pk == nil {
			return nil, domain.ErrUnauthorized
		}
		if len(userHandle) > 0 && subtle.ConstantTimeCompare(userHandle, passkeyUserHandle(pk.UserID)) != 1 {
			return nil, domain.ErrUnauthorized
		}
		u, err := s.store.GetUserByID(ctx, pk.UserID)
		if err != nil || u == nil || u.Disabled {
			return nil, domain.ErrUnauthorized
		}
		allPKs, err := s.store.ListPasskeys(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		creds := make([]webauthn.Credential, 0, len(allPKs))
		for _, item := range allPKs {
			if wc, decOK := decodeWebAuthnCredential(item); decOK {
				creds = append(creds, wc)
			}
		}
		matchedUser = u
		matchedPK = pk
		return webauthnUser{user: *u, credentials: creds}, nil
	}

	_, verifiedCred, err := wa.ValidatePasskeyLogin(discoverableHandler, *ent.session, parsed)
	if err != nil || matchedUser == nil || matchedPK == nil {
		if err != nil {
			s.logWarn("passkey login verification failed", "error", err.Error())
		}
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:     domain.AuditCategoryAuth,
			Action:       domain.AuditActionLoginFailed,
			Result:       domain.AuditResultFailed,
			ActorType:    domain.AuditActorSystem,
			TargetType:   "passkey",
			IPAddress:    ip,
			Summary:      "Passkey sign-in assertion verification failed",
			MetadataJSON: MarshalAuditMetadata(map[string]any{"method": "passkey", "reason": "assertion_failed"}),
		})
		return TokenPair{}, domain.ErrUnauthorized
	}

	now := s.now()
	if verifiedCred != nil {
		credJSONBytes, mErr := json.Marshal(verifiedCred)
		credJSON := matchedPK.CredentialJSON
		if mErr == nil {
			credJSON = string(credJSONBytes)
		}
		_ = s.store.UpdatePasskeyUsage(
			ctx,
			matchedPK.ID,
			verifiedCred.Authenticator.SignCount,
			verifiedCred.Flags.BackupEligible,
			verifiedCred.Flags.BackupState,
			verifiedCred.Authenticator.CloneWarning,
			credJSON,
			now,
		)
		if verifiedCred.Authenticator.CloneWarning {
			s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
				Category:     domain.AuditCategoryAuth,
				Action:       domain.AuditActionPasskeyCloneWarning,
				Result:       domain.AuditResultSuccess,
				ActorType:    domain.AuditActorSystem,
				ActorID:      strconv.FormatInt(matchedUser.ID, 10),
				ActorName:    matchedUser.Username,
				TargetType:   "passkey",
				TargetID:     strconv.FormatInt(matchedPK.ID, 10),
				IPAddress:    ip,
				Summary:      fmt.Sprintf("Passkey %q triggered authenticator clone warning during sign-in", matchedPK.Name),
				MetadataJSON: MarshalAuditMetadata(map[string]any{"passkey_id": matchedPK.ID, "name": matchedPK.Name, "sign_count": verifiedCred.Authenticator.SignCount, "clone_warning": true}),
			})
		}
	}
	_ = s.store.TouchUserLastLogin(ctx, matchedUser.ID, now)

	pair, err := s.issueDualTokenSession(ctx, *matchedUser, "passkey", userAgent, ip)
	if err != nil {
		return TokenPair{}, err
	}
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryAuth,
		Action:       domain.AuditActionPasskeyLogin,
		Result:       domain.AuditResultSuccess,
		ActorType:    domain.AuditActorUser,
		ActorID:      strconv.FormatInt(matchedUser.ID, 10),
		ActorName:    matchedUser.Username,
		TargetType:   "passkey",
		TargetID:     strconv.FormatInt(matchedPK.ID, 10),
		IPAddress:    ip,
		Summary:      fmt.Sprintf("Signed in via Passkey %q (%s)", matchedPK.Name, matchedUser.Role),
		MetadataJSON: MarshalAuditMetadata(map[string]any{"passkey_id": matchedPK.ID, "name": matchedPK.Name, "role": matchedUser.Role}),
	})
	return pair, nil
}

func decodeWebAuthnCredential(pk domain.PasskeyCredential) (webauthn.Credential, bool) {
	if strings.TrimSpace(pk.CredentialJSON) != "" {
		var wc webauthn.Credential
		if err := json.Unmarshal([]byte(pk.CredentialJSON), &wc); err == nil && len(wc.ID) > 0 {
			return wc, true
		}
	}
	rawID, err := base64.RawURLEncoding.DecodeString(pk.CredentialID)
	if err != nil || len(rawID) == 0 {
		return webauthn.Credential{}, false
	}
	transports := make([]protocol.AuthenticatorTransport, 0, len(pk.Transports))
	for _, tr := range pk.Transports {
		if strings.TrimSpace(tr) != "" {
			transports = append(transports, protocol.AuthenticatorTransport(tr))
		}
	}
	aaguid, _ := hex.DecodeString(pk.AAGUID)
	return webauthn.Credential{
		ID:              rawID,
		PublicKey:       pk.PublicKey,
		AttestationType: pk.AttestationType,
		Transport:       transports,
		Flags: webauthn.CredentialFlags{
			BackupEligible: pk.BackupEligible,
			BackupState:    pk.BackupState,
		},
		Authenticator: webauthn.Authenticator{
			AAGUID:       aaguid,
			SignCount:    pk.SignCount,
			CloneWarning: pk.CloneWarning,
		},
	}, true
}
