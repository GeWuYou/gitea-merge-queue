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

	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"github.com/gin-gonic/gin"
)

type oauthStatePayload struct {
	State        string `json:"s"`
	CodeVerifier string `json:"v"`
	ExpiresAt    int64  `json:"e"`
}

// StartGiteaOAuth initiates the OAuth2 Authorization Code + PKCE flow against Gitea.
func (s *Service) StartGiteaOAuth(c *gin.Context) {
	if !s.GiteaOAuthEnabled() {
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
	}
	rawJSON, _ := json.Marshal(payload)
	encoded := base64.RawURLEncoding.EncodeToString(rawJSON)
	sig := base64.RawURLEncoding.EncodeToString(computeHS256(s.jwtSecret, "oauth_state:"+encoded))

	http.SetCookie(c.Writer, &http.Cookie{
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
	q.Set("client_id", s.opts.GiteaOAuthClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", "read:user")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")

	authorizeURL := s.opts.GiteaPublicURL + "/login/oauth/authorize?" + q.Encode()
	c.Redirect(http.StatusFound, authorizeURL)
}

// HandleGiteaCallback validates PKCE/state, exchanges the authorization code, upserts the user,
// sets the rotating HttpOnly Refresh Cookie, and redirects to /.
func (s *Service) HandleGiteaCallback(c *gin.Context) {
	clearStateCookie := func() {
		http.SetCookie(c.Writer, &http.Cookie{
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

	if !s.GiteaOAuthEnabled() {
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
		c.Redirect(http.StatusFound, "/?auth_error=invalid_state")
		return
	}

	ctx := c.Request.Context()
	giteaAccessToken, err := s.exchangeGiteaCode(ctx, code, payload.CodeVerifier, s.oauthCallbackURL(c.Request))
	if err != nil {
		c.Redirect(http.StatusFound, "/?auth_error=token_exchange_failed")
		return
	}
	giteaUser, err := s.fetchGiteaUser(ctx, giteaAccessToken)
	if err != nil || giteaUser.Login == "" {
		c.Redirect(http.StatusFound, "/?auth_error=profile_fetch_failed")
		return
	}

	defaultRole := string(RoleViewer)
	if giteaUser.IsAdmin {
		defaultRole = string(RoleAdmin)
	}
	displayName := strings.TrimSpace(giteaUser.FullName)
	if displayName == "" {
		displayName = giteaUser.Login
	}
	user, err := s.store.UpsertUserByExternal(ctx, domain.User{
		Username:    giteaUser.Login,
		DisplayName: displayName,
		AvatarURL:   giteaUser.AvatarURL,
		Email:       giteaUser.Email,
		Source:      "gitea_oauth",
		ExternalID:  strconv.FormatInt(giteaUser.ID, 10),
	}, defaultRole)
	if err != nil {
		c.Redirect(http.StatusFound, "/?auth_error=user_sync_failed")
		return
	}
	if user.Disabled {
		c.Redirect(http.StatusFound, "/?auth_error=account_disabled")
		return
	}

	pair, err := s.issueDualTokenSession(ctx, user, "gitea_oauth", c.Request.UserAgent(), c.ClientIP())
	if err != nil {
		c.Redirect(http.StatusFound, "/?auth_error=session_issue_failed")
		return
	}
	_ = s.store.AppendEvent(ctx, domain.AuditEvent{
		RepoFullName: "_system",
		Kind:         "auth_login",
		Actor:        user.Username,
		Message:      fmt.Sprintf("Signed in via Gitea OAuth2 (%s)", user.Role),
	})

	SetRefreshCookie(c.Writer, c.Request, pair.RefreshToken, s.RefreshTTLSeconds())
	c.Redirect(http.StatusFound, "/")
}

func (s *Service) oauthCallbackURL(r *http.Request) string {
	if s.opts.PublicURL != "" {
		return s.opts.PublicURL + "/api/v1/auth/oauth/gitea/callback"
	}
	scheme := "http"
	if IsRequestHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/api/v1/auth/oauth/gitea/callback"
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

func (s *Service) exchangeGiteaCode(ctx context.Context, code, codeVerifier, redirectURI string) (string, error) {
	form := url.Values{}
	form.Set("client_id", s.opts.GiteaOAuthClientID)
	form.Set("client_secret", s.opts.GiteaOAuthClientSecret)
	form.Set("code", code)
	form.Set("grant_type", "authorization_code")
	form.Set("redirect_uri", redirectURI)
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}
	tokenURL := strings.TrimSuffix(s.opts.GiteaURL, "/api/v1") + "/login/oauth/access_token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("gitea oauth token endpoint returned %d", resp.StatusCode)
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("missing access_token in gitea oauth response")
	}
	return out.AccessToken, nil
}

type giteaOAuthUser struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	FullName  string `json:"full_name"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatar_url"`
	IsAdmin   bool   `json:"is_admin"`
}

func (s *Service) fetchGiteaUser(ctx context.Context, accessToken string) (giteaOAuthUser, error) {
	var u giteaOAuthUser
	userURL := strings.TrimSuffix(s.opts.GiteaURL, "/api/v1") + "/api/v1/user"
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
		return u, fmt.Errorf("gitea user profile returned %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, &u); err != nil {
		return u, err
	}
	return u, nil
}
