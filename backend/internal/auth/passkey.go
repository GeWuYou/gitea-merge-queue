package auth

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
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
	userID    string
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

func passkeyUserHandle(userID string) []byte {
	return []byte("mr:uid:" + userID)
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
	rpID := s.resolveWebAuthnRPID(r)
	if rpID == "" {
		return "", nil, fmt.Errorf("%w: unable to determine WebAuthn RP ID (configure MERGERAIL_PUBLIC_URL or MERGERAIL_WEBAUTHN_RP_ID)", domain.ErrInvalidPolicy)
	}
	origins := s.collectWebAuthnOrigins(r, rpID)
	return rpID, origins, nil
}

func (s *Service) resolveWebAuthnRPID(r *http.Request) string {
	if rpID := strings.TrimSpace(s.opts.WebAuthnRPID); rpID != "" {
		return rpID
	}
	if host := hostnameFromURL(s.opts.PublicURL); host != "" {
		return host
	}
	if host := firstHostnameFromURLs(s.opts.WebAuthnRPOrigins); host != "" {
		return host
	}
	if host := firstHostnameFromURLs(s.opts.TrustedOrigins); host != "" {
		return host
	}
	return hostnameFromRequest(r)
}

func hostnameFromURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func firstHostnameFromURLs(urls []string) string {
	for _, raw := range urls {
		if host := hostnameFromURL(raw); host != "" {
			return host
		}
	}
	return ""
}

func hostnameFromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
		return strings.ToLower(h)
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

func (s *Service) collectWebAuthnOrigins(r *http.Request, rpID string) []string {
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
	return origins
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

func (s *Service) loadUserWebAuthnCredentials(ctx context.Context, userID string) ([]webauthn.Credential, []protocol.CredentialDescriptor, error) {
	existing, err := s.store.ListPasskeys(ctx, userID)
	if err != nil {
		return nil, nil, err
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
	return creds, exclusions, nil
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
