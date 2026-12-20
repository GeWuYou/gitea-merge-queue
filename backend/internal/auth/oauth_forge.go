package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/requestid"
	"github.com/gin-gonic/gin"
)

type oauthStatePayload struct {
	State        string `json:"s"`
	CodeVerifier string `json:"v"`
	ExpiresAt    int64  `json:"e"`
	ReturnTo     string `json:"r,omitempty"`
}

// SanitizeReturnTo validates an optional post-login relative redirect target.
// Rejects protocol-relative URLs, absolute URLs, backslashes, control characters, and values > 512 chars.
func SanitizeReturnTo(raw string) string {
	rt := strings.TrimSpace(raw)
	if rt == "" || len(rt) > 512 {
		return "/"
	}
	if !strings.HasPrefix(rt, "/") || strings.HasPrefix(rt, "//") {
		return "/"
	}
	if strings.ContainsAny(rt, "\r\n\\") {
		return "/"
	}
	for i := 0; i < len(rt); i++ {
		if rt[i] < 0x20 || rt[i] == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(rt)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return rt
}

// StartForgeOAuth initiates the OAuth2 Authorization Code + PKCE flow against the configured Forge (Gitea/Forgejo).
func (s *Service) StartForgeOAuth(c *gin.Context) {
	if !s.ForgeOAuthEnabled() {
		c.Redirect(http.StatusFound, "/?auth_error=oauth_not_configured")
		return
	}
	state, err := randomTokenString(24)
	if err != nil {
		c.Redirect(http.StatusFound, "/?auth_error=oauth_state_failed")
		return
	}
	verifier, err := randomTokenString(32)
	if err != nil {
		c.Redirect(http.StatusFound, "/?auth_error=oauth_pkce_failed")
		return
	}
	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	payload := oauthStatePayload{
		State:        state,
		CodeVerifier: verifier,
		ExpiresAt:    s.now().Add(10 * time.Minute).Unix(),
		ReturnTo:     SanitizeReturnTo(c.Query("return_to")),
	}
	rawJSON, _ := json.Marshal(payload)
	encoded := base64.RawURLEncoding.EncodeToString(rawJSON)
	sig := base64.RawURLEncoding.EncodeToString(computeHS256(s.jwtSecret, "oauth_state:"+encoded))

	http.SetCookie(c.Writer, &http.Cookie{ //nolint:gosec // G124: Secure mirrors IsRequestHTTPS so local HTTP OAuth works while HTTPS enforces Secure
		Name:     OAuthStateCookieName,
		Value:    encoded + "." + sig,
		Path:     RefreshCookiePath,
		HttpOnly: true,
		Secure:   IsRequestHTTPS(c.Request),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})

	redirectURI := s.oauthCallbackURL(c.Request)
	q := url.Values{}
	q.Set("client_id", s.opts.ForgeOAuthClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", "read:user write:repository read:organization")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")

	authorizeURL := s.opts.ForgePublicURL + "/login/oauth/authorize?" + q.Encode()
	c.Redirect(http.StatusFound, authorizeURL)
}

// HandleForgeCallback validates PKCE/state, exchanges the authorization code, upserts the user,
// sets the rotating HttpOnly Refresh Cookie, and redirects to /.
func (s *Service) HandleForgeCallback(c *gin.Context) {
	clearStateCookie := func() {
		http.SetCookie(c.Writer, &http.Cookie{ //nolint:gosec // G124: Secure mirrors IsRequestHTTPS for state cookie cleanup
			Name:     OAuthStateCookieName,
			Value:    "",
			Path:     RefreshCookiePath,
			HttpOnly: true,
			Secure:   IsRequestHTTPS(c.Request),
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
	}
	defer clearStateCookie()

	if !s.ForgeOAuthEnabled() {
		c.Redirect(http.StatusFound, "/?auth_error=oauth_not_configured")
		return
	}
	if errParam := strings.TrimSpace(c.Query("error")); errParam != "" {
		c.Redirect(http.StatusFound, "/?auth_error="+url.QueryEscape(errParam))
		return
	}
	code := strings.TrimSpace(c.Query("code"))
	state := strings.TrimSpace(c.Query("state"))
	if code == "" || state == "" {
		c.Redirect(http.StatusFound, "/?auth_error=missing_code")
		return
	}
	cookieVal, err := c.Cookie(OAuthStateCookieName)
	if err != nil || cookieVal == "" {
		c.Redirect(http.StatusFound, "/?auth_error=missing_state_cookie")
		return
	}
	payload, err := s.verifyOAuthStateCookie(cookieVal)
	if err != nil || subtle.ConstantTimeCompare([]byte(payload.State), []byte(state)) != 1 {
		s.logWarn("forge oauth callback rejected: invalid state", "reason", errString(err))
		s.recordSecurityAudit(c.Request.Context(), domain.SecurityAuditLog{
			Category:     domain.AuditCategoryAuth,
			Action:       domain.AuditActionLoginFailed,
			Result:       domain.AuditResultFailed,
			ActorType:    domain.AuditActorSystem,
			TargetType:   "oauth",
			TargetID:     s.opts.ForgeType,
			IPAddress:    c.ClientIP(),
			RequestID:    requestid.FromContext(c),
			Summary:      fmt.Sprintf("Rejected %s OAuth2 callback: invalid state", forge.DisplayName(s.opts.ForgeType)),
			MetadataJSON: MarshalAuditMetadata(map[string]any{"method": "oauth", "reason": "invalid_state", "forge_type": s.opts.ForgeType}),
		})
		c.Redirect(http.StatusFound, "/?auth_error=invalid_state")
		return
	}

	ctx := c.Request.Context()
	tokenResp, err := s.exchangeForgeCode(ctx, code, payload.CodeVerifier, s.oauthCallbackURL(c.Request))
	if err != nil {
		s.logWarn("forge oauth token exchange failed", "forge_type", s.opts.ForgeType, "error", err.Error())
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:     domain.AuditCategoryAuth,
			Action:       domain.AuditActionLoginFailed,
			Result:       domain.AuditResultFailed,
			ActorType:    domain.AuditActorSystem,
			TargetType:   "oauth",
			TargetID:     s.opts.ForgeType,
			IPAddress:    c.ClientIP(),
			RequestID:    requestid.FromContext(c),
			Summary:      fmt.Sprintf("%s OAuth2 token exchange failed", forge.DisplayName(s.opts.ForgeType)),
			MetadataJSON: MarshalAuditMetadata(map[string]any{"method": "oauth", "reason": "token_exchange_failed", "forge_type": s.opts.ForgeType}),
		})
		c.Redirect(http.StatusFound, "/?auth_error=token_exchange_failed")
		return
	}
	forgeUser, err := s.fetchForgeUser(ctx, tokenResp.AccessToken)
	if err != nil || forgeUser.Login == "" {
		s.logWarn("forge oauth user profile fetch failed", "forge_type", s.opts.ForgeType, "error", errString(err))
		c.Redirect(http.StatusFound, "/?auth_error=profile_fetch_failed")
		return
	}

	defaultRole := string(s.defaultOAuthRole())
	if forgeUser.IsAdmin {
		defaultRole = string(RoleAdmin)
	}
	displayName := strings.TrimSpace(forgeUser.FullName)
	if displayName == "" {
		displayName = forgeUser.Login
	}
	oauthSource := s.opts.ForgeType + "_oauth"
	user, err := s.store.UpsertUserByExternal(ctx, domain.User{
		Username:    forgeUser.Login,
		DisplayName: displayName,
		AvatarURL:   s.RewritePublicURL(forgeUser.AvatarURL),
		Email:       forgeUser.Email,
		Source:      oauthSource,
		ExternalID:  strconv.FormatInt(forgeUser.ID, 10),
	}, defaultRole)
	if err != nil {
		s.logWarn("forge oauth user sync failed", "username", forgeUser.Login, "error", err.Error())
		c.Redirect(http.StatusFound, "/?auth_error=user_sync_failed")
		return
	}
	if user.Disabled {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:     domain.AuditCategoryAuth,
			Action:       domain.AuditActionLoginFailed,
			Result:       domain.AuditResultDenied,
			ActorType:    domain.AuditActorUser,
			ActorID:      strconv.FormatInt(user.ID, 10),
			ActorName:    user.Username,
			TargetType:   "user",
			TargetID:     strconv.FormatInt(user.ID, 10),
			IPAddress:    c.ClientIP(),
			RequestID:    requestid.FromContext(c),
			Summary:      fmt.Sprintf("Denied %s OAuth2 sign-in for disabled user %s", forge.DisplayName(s.opts.ForgeType), user.Username),
			MetadataJSON: MarshalAuditMetadata(map[string]any{"method": "oauth", "reason": "account_disabled", "forge_type": s.opts.ForgeType}),
		})
		c.Redirect(http.StatusFound, "/?auth_error=account_disabled")
		return
	}
	s.persistForgeOAuthToken(ctx, user.ID, tokenResp)

	pair, err := s.issueDualTokenSession(ctx, user, oauthSource, c.Request.UserAgent(), c.ClientIP())
	if err != nil {
		s.logWarn("forge oauth session issuance failed", "username", user.Username, "error", err.Error())
		c.Redirect(http.StatusFound, "/?auth_error=session_issue_failed")
		return
	}
	s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryAuth,
		Action:       domain.AuditActionOAuthLogin,
		Result:       domain.AuditResultSuccess,
		ActorType:    domain.AuditActorUser,
		ActorID:      strconv.FormatInt(user.ID, 10),
		ActorName:    user.Username,
		TargetType:   "session",
		TargetID:     shortID(pair.Actor.SessionFamilyID),
		IPAddress:    c.ClientIP(),
		RequestID:    requestid.FromContext(c),
		Summary:      fmt.Sprintf("Signed in via %s OAuth2 (%s)", forge.DisplayName(s.opts.ForgeType), user.Role),
		MetadataJSON: MarshalAuditMetadata(map[string]any{"forge_type": s.opts.ForgeType, "role": user.Role}),
	})

	SetRefreshCookie(c.Writer, c.Request, pair.RefreshToken, s.RefreshTTLSeconds())
	c.Redirect(http.StatusFound, SanitizeReturnTo(payload.ReturnTo))
}

func (s *Service) oauthCallbackURL(r *http.Request) string {
	if s.opts.PublicURL != "" {
		return s.opts.PublicURL + "/api/v1/auth/oauth/forge/callback"
	}
	scheme := "http"
	if IsRequestHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/api/v1/auth/oauth/forge/callback"
}

func (s *Service) verifyOAuthStateCookie(val string) (oauthStatePayload, error) {
	var zero oauthStatePayload
	parts := strings.Split(val, ".")
	if len(parts) != 2 {
		return zero, fmt.Errorf("malformed oauth state")
	}
	expected := computeHS256(s.jwtSecret, "oauth_state:"+parts[0])
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || subtle.ConstantTimeCompare(gotSig, expected) != 1 {
		return zero, fmt.Errorf("invalid oauth state signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return zero, err
	}
	var p oauthStatePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return zero, err
	}
	if s.now().Unix() > p.ExpiresAt {
		return zero, fmt.Errorf("oauth state expired")
	}
	return p, nil
}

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
		var oauthErr struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if json.Unmarshal(body, &oauthErr) == nil && (oauthErr.Error != "" || oauthErr.Description != "") {
			desc := truncateSanitized(oauthErr.Description, 160)
			if desc != "" {
				return out, fmt.Errorf("forge oauth token endpoint returned %d (%s: %s)", resp.StatusCode, truncateSanitized(oauthErr.Error, 64), desc)
			}
			return out, fmt.Errorf("forge oauth token endpoint returned %d (%s)", resp.StatusCode, truncateSanitized(oauthErr.Error, 64))
		}
		return out, fmt.Errorf("forge oauth token endpoint returned %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return out, fmt.Errorf("missing access_token in forge oauth response")
	}
	return out, nil
}

func (s *Service) persistForgeOAuthToken(ctx context.Context, userID int64, tok forgeOAuthToken) {
	if userID <= 0 || tok.AccessToken == "" {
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
func (s *Service) GetUserForgeAccessToken(ctx context.Context, userID int64) (string, bool, error) {
	if userID <= 0 {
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
	if expiresAt != nil && !expiresAt.IsZero() && now.Add(2*time.Minute).After(*expiresAt) {
		if refreshEnc != "" && s.ForgeOAuthEnabled() {
			refreshToken, rDecErr := s.decryptOAuthSecret(refreshEnc)
			if rDecErr == nil && refreshToken != "" {
				refreshed, rErr := s.refreshForgeOAuthToken(ctx, refreshToken)
				if rErr == nil && refreshed.AccessToken != "" {
					if refreshed.RefreshToken == "" {
						refreshed.RefreshToken = refreshToken
					}
					s.persistForgeOAuthToken(ctx, userID, refreshed)
					return refreshed.AccessToken, true, nil
				}
			}
		}
		if now.After(*expiresAt) {
			return "", false, nil
		}
	}
	return accessToken, true, nil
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

type forgeOAuthUser struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	FullName  string `json:"full_name"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatar_url"`
	IsAdmin   bool   `json:"is_admin"`
}

func (s *Service) fetchForgeUser(ctx context.Context, accessToken string) (forgeOAuthUser, error) {
	var u forgeOAuthUser
	userURL := strings.TrimSuffix(s.opts.ForgeURL, "/api/v1") + "/api/v1/user"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userURL, nil)
	if err != nil {
		return u, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return u, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return u, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return u, fmt.Errorf("forge user profile returned %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, &u); err != nil {
		return u, err
	}
	return u, nil
}

func (s *Service) logWarn(msg string, args ...any) {
	if s != nil && s.logger != nil {
		s.logger.Warn(msg, args...)
	}
}

func errString(err error) string {
	if err == nil {
		return "empty"
	}
	return err.Error()
}

func truncateSanitized(v string, maxLen int) string {
	v = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(v, "\n", " "), "\r", " "))
	if len(v) > maxLen {
		return v[:maxLen]
	}
	return v
}
