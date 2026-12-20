package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type forgeOAuthToken struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

func (s *Service) exchangeForgeCode(ctx context.Context, code, codeVerifier, redirectURI string) (forgeOAuthToken, error) {
	form := url.Values{}
	form.Set("client_id", s.opts.ForgeOAuthClientID)
	form.Set("client_secret", s.opts.ForgeOAuthClientSecret)
	form.Set("code", code)
	form.Set("grant_type", "authorization_code")
	form.Set("redirect_uri", redirectURI)
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}
	return s.requestForgeOAuthToken(ctx, form)
}

func (s *Service) refreshForgeOAuthToken(ctx context.Context, refreshToken string) (forgeOAuthToken, error) {
	form := url.Values{}
	form.Set("client_id", s.opts.ForgeOAuthClientID)
	form.Set("client_secret", s.opts.ForgeOAuthClientSecret)
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	return s.requestForgeOAuthToken(ctx, form)
}

func (s *Service) requestForgeOAuthToken(ctx context.Context, form url.Values) (forgeOAuthToken, error) {
	var out forgeOAuthToken
	tokenURL := strings.TrimSuffix(s.opts.ForgeURL, "/api/v1") + "/login/oauth/access_token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return out, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return out, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out, formatForgeOAuthTokenError(resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return out, fmt.Errorf("missing access_token in forge oauth response")
	}
	return out, nil
}

func formatForgeOAuthTokenError(statusCode int, body []byte) error {
	var oauthErr struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if json.Unmarshal(body, &oauthErr) == nil && (oauthErr.Error != "" || oauthErr.Description != "") {
		desc := truncateSanitized(oauthErr.Description, 160)
		if desc != "" {
			return fmt.Errorf("forge oauth token endpoint returned %d (%s: %s)", statusCode, truncateSanitized(oauthErr.Error, 64), desc)
		}
		return fmt.Errorf("forge oauth token endpoint returned %d (%s)", statusCode, truncateSanitized(oauthErr.Error, 64))
	}
	return fmt.Errorf("forge oauth token endpoint returned %d", statusCode)
}

func (s *Service) persistForgeOAuthToken(ctx context.Context, userID string, tok forgeOAuthToken) {
	if strings.TrimSpace(userID) == "" || tok.AccessToken == "" {
		return
	}
	accessEnc, err := s.encryptOAuthSecret(tok.AccessToken)
	if err != nil {
		return
	}
	refreshEnc, err := s.encryptOAuthSecret(tok.RefreshToken)
	if err != nil {
		refreshEnc = ""
	}
	var expPtr *time.Time
	if tok.ExpiresIn > 0 {
		exp := s.now().Add(time.Duration(tok.ExpiresIn) * time.Second)
		expPtr = &exp
	}
	_ = s.store.SaveUserGiteaOAuthToken(ctx, userID, accessEnc, refreshEnc, expPtr)
}

// GetUserForgeAccessToken decrypts the user's cached Forge OAuth2 access token,
// refreshing it transparently when near expiry.
func (s *Service) GetUserForgeAccessToken(ctx context.Context, userID string) (string, bool, error) {
	if strings.TrimSpace(userID) == "" {
		return "", false, nil
	}
	accessEnc, refreshEnc, expiresAt, err := s.store.GetUserGiteaOAuthToken(ctx, userID)
	if err != nil || accessEnc == "" {
		return "", false, err
	}
	accessToken, err := s.decryptOAuthSecret(accessEnc)
	if err != nil || accessToken == "" {
		return "", false, nil //nolint:nilerr // treat undecryptable/rotated secret as unavailable token so caller falls back cleanly
	}
	now := s.now()
	if !isForgeTokenNearExpiry(expiresAt, now) {
		return accessToken, true, nil
	}
	if refreshed, ok := s.tryRefreshForgeAccessToken(ctx, userID, refreshEnc); ok {
		return refreshed, true, nil
	}
	if now.After(*expiresAt) {
		return "", false, nil
	}
	return accessToken, true, nil
}

func isForgeTokenNearExpiry(expiresAt *time.Time, now time.Time) bool {
	return expiresAt != nil && !expiresAt.IsZero() && now.Add(2*time.Minute).After(*expiresAt)
}

func (s *Service) tryRefreshForgeAccessToken(ctx context.Context, userID, refreshEnc string) (string, bool) {
	if refreshEnc == "" || !s.ForgeOAuthEnabled() {
		return "", false
	}
	refreshToken, err := s.decryptOAuthSecret(refreshEnc)
	if err != nil || refreshToken == "" {
		return "", false
	}
	refreshed, err := s.refreshForgeOAuthToken(ctx, refreshToken)
	if err != nil || refreshed.AccessToken == "" {
		return "", false
	}
	if refreshed.RefreshToken == "" {
		refreshed.RefreshToken = refreshToken
	}
	s.persistForgeOAuthToken(ctx, userID, refreshed)
	return refreshed.AccessToken, true
}

func (s *Service) oauthTokenCipher() (cipher.AEAD, error) {
	keyInput := make([]byte, 0, len("gitea_oauth_token_enc_v1:")+len(s.jwtSecret))
	keyInput = append(keyInput, "gitea_oauth_token_enc_v1:"...)
	keyInput = append(keyInput, s.jwtSecret...)
	sum := sha256.Sum256(keyInput)
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (s *Service) encryptOAuthSecret(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	gcm, err := s.oauthTokenCipher()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (s *Service) decryptOAuthSecret(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", err
	}
	gcm, err := s.oauthTokenCipher()
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", fmt.Errorf("oauth ciphertext too short")
	}
	plain, err := gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
