package auth

import (
	"context"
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
	defer clearOAuthStateCookie(c)

	code, payload, authErr := s.validateForgeCallbackRequest(c)
	if authErr != "" {
		c.Redirect(http.StatusFound, "/?auth_error="+authErr)
		return
	}

	ctx := c.Request.Context()
	tokenResp, err := s.exchangeForgeCode(ctx, code, payload.CodeVerifier, s.oauthCallbackURL(c.Request))
	if err != nil {
		s.logWarn("forge oauth token exchange failed", "forge_type", s.opts.ForgeType, "error", err.Error())
		s.auditForgeOAuthFailure(c, "token_exchange_failed", fmt.Sprintf("%s OAuth2 token exchange failed", forge.DisplayName(s.opts.ForgeType)))
		c.Redirect(http.StatusFound, "/?auth_error=token_exchange_failed")
		return
	}
	forgeUser, err := s.fetchForgeUser(ctx, tokenResp.AccessToken)
	if err != nil || forgeUser.Login == "" {
		s.logWarn("forge oauth user profile fetch failed", "forge_type", s.opts.ForgeType, "error", errString(err))
		c.Redirect(http.StatusFound, "/?auth_error=profile_fetch_failed")
		return
	}

	oauthSource := s.opts.ForgeType + "_oauth"
	user, err := s.upsertForgeOAuthUser(ctx, forgeUser, oauthSource)
	if err != nil {
		s.logWarn("forge oauth user sync failed", "username", forgeUser.Login, "error", err.Error())
		c.Redirect(http.StatusFound, "/?auth_error=user_sync_failed")
		return
	}
	if user.Disabled {
		s.recordSecurityAudit(ctx, domain.SecurityAuditLog{
			Category:      domain.AuditCategoryAuth,
			Action:        domain.AuditActionLoginFailed,
			Result:        domain.AuditResultDenied,
			ActorType:     domain.AuditActorUser,
			ActorID:       user.ID,
			ActorName:     user.Username,
			TargetType:    "user",
			TargetID:      user.ID,
			IPAddress:     c.ClientIP(),
			RequestID:     requestid.FromContext(c),
			Summary:       fmt.Sprintf("Denied %s OAuth2 sign-in for disabled user %s", forge.DisplayName(s.opts.ForgeType), user.Username),
			SummaryKey:    "audit_summary.login_failed",
			SummaryParams: map[string]string{"method": "oauth", "reason": "account_disabled", "username": user.Username, "forge": forge.DisplayName(s.opts.ForgeType)},
			MetadataJSON:  MarshalAuditMetadata(map[string]any{"method": "oauth", "reason": "account_disabled", "forge_type": s.opts.ForgeType}),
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
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionOAuthLogin,
		Result:        domain.AuditResultSuccess,
		ActorType:     domain.AuditActorUser,
		ActorID:       user.ID,
		ActorName:     user.Username,
		TargetType:    "session",
		TargetID:      shortID(pair.Actor.SessionFamilyID),
		IPAddress:     c.ClientIP(),
		RequestID:     requestid.FromContext(c),
		Summary:       fmt.Sprintf("Signed in via %s OAuth2 (%s)", forge.DisplayName(s.opts.ForgeType), user.Role),
		SummaryKey:    "audit_summary.oauth_login",
		SummaryParams: map[string]string{"forge": forge.DisplayName(s.opts.ForgeType), "role": user.Role},
		MetadataJSON:  MarshalAuditMetadata(map[string]any{"forge_type": s.opts.ForgeType, "role": user.Role}),
	})

	SetRefreshCookie(c.Writer, c.Request, pair.RefreshToken, s.RefreshTTLSeconds())
	c.Redirect(http.StatusFound, SanitizeReturnTo(payload.ReturnTo))
}

func clearOAuthStateCookie(c *gin.Context) {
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

func (s *Service) validateForgeCallbackRequest(c *gin.Context) (string, oauthStatePayload, string) {
	if !s.ForgeOAuthEnabled() {
		return "", oauthStatePayload{}, "oauth_not_configured"
	}
	if errParam := strings.TrimSpace(c.Query("error")); errParam != "" {
		return "", oauthStatePayload{}, url.QueryEscape(errParam)
	}
	code := strings.TrimSpace(c.Query("code"))
	state := strings.TrimSpace(c.Query("state"))
	if code == "" || state == "" {
		return "", oauthStatePayload{}, "missing_code"
	}
	cookieVal, err := c.Cookie(OAuthStateCookieName)
	if err != nil || cookieVal == "" {
		return "", oauthStatePayload{}, "missing_state_cookie"
	}
	payload, err := s.verifyOAuthStateCookie(cookieVal)
	if err != nil || subtle.ConstantTimeCompare([]byte(payload.State), []byte(state)) != 1 {
		s.logWarn("forge oauth callback rejected: invalid state", "reason", errString(err))
		s.auditForgeOAuthFailure(c, "invalid_state", fmt.Sprintf("Rejected %s OAuth2 callback: invalid state", forge.DisplayName(s.opts.ForgeType)))
		return "", oauthStatePayload{}, "invalid_state"
	}
	return code, payload, ""
}

func (s *Service) auditForgeOAuthFailure(c *gin.Context, reason, summary string) {
	s.recordSecurityAudit(c.Request.Context(), domain.SecurityAuditLog{
		Category:      domain.AuditCategoryAuth,
		Action:        domain.AuditActionLoginFailed,
		Result:        domain.AuditResultFailed,
		ActorType:     domain.AuditActorSystem,
		TargetType:    "oauth",
		TargetID:      s.opts.ForgeType,
		IPAddress:     c.ClientIP(),
		RequestID:     requestid.FromContext(c),
		Summary:       summary,
		SummaryKey:    "audit_summary.login_failed",
		SummaryParams: map[string]string{"method": "oauth", "reason": reason, "forge": forge.DisplayName(s.opts.ForgeType)},
		MetadataJSON:  MarshalAuditMetadata(map[string]any{"method": "oauth", "reason": reason, "forge_type": s.opts.ForgeType}),
	})
}

func (s *Service) upsertForgeOAuthUser(ctx context.Context, forgeUser forgeOAuthUser, oauthSource string) (domain.User, error) {
	defaultRole := string(s.defaultOAuthRole(ctx))
	if forgeUser.IsAdmin {
		defaultRole = string(RoleAdmin)
	}
	displayName := strings.TrimSpace(forgeUser.FullName)
	if displayName == "" {
		displayName = forgeUser.Login
	}
	return s.store.UpsertUserByExternal(ctx, domain.User{
		Username:    forgeUser.Login,
		DisplayName: displayName,
		AvatarURL:   s.RewritePublicURL(forgeUser.AvatarURL),
		Email:       forgeUser.Email,
		Source:      oauthSource,
		ExternalID:  strconv.FormatInt(forgeUser.ID, 10),
	}, defaultRole)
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
