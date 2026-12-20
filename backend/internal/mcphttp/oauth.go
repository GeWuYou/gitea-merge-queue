package mcphttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/gin-gonic/gin"
)

func (h *Handler) handleProtectedResourceMetadata(c *gin.Context) {
	base := h.authSvc.PublicBaseURL(c.Request)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"resource":                 h.authSvc.CanonicalMCPResourceURL(c.Request),
		"authorization_servers":    []string{base},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         auth.MCPOAuthScopes(),
	})
}

func (h *Handler) handleAuthorizationServerMetadata(c *gin.Context) {
	base := h.authSvc.PublicBaseURL(c.Request)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"issuer":                                base,
		"authorization_endpoint":                base + "/oauth/authorize",
		"token_endpoint":                        base + "/oauth/token",
		"registration_endpoint":                 base + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                      auth.MCPOAuthScopes(),
	})
}

func (h *Handler) handleOAuthRegister(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if ok, retry := h.authSvc.AllowOAuthRegisterRate(c.ClientIP()); !ok {
		c.Header("Retry-After", auth.FormatRetryAfter(retry))
		c.JSON(http.StatusTooManyRequests, auth.OAuthError{
			Code:        "invalid_client_metadata",
			Description: "too many client registration attempts; try again later",
		})
		return
	}

	raw, err := readLimitedBody(c.Request.Body, maxOAuthBodyBytes)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		c.JSON(status, auth.OAuthError{
			Code:        "invalid_client_metadata",
			Description: err.Error(),
		})
		return
	}

	var req auth.OAuthClientRegistrationRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		c.JSON(http.StatusBadRequest, auth.OAuthError{
			Code:        "invalid_client_metadata",
			Description: "invalid JSON registration payload",
		})
		return
	}

	client, err := h.authSvc.RegisterOAuthClient(c.Request.Context(), req)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidPolicy) {
			c.JSON(http.StatusBadRequest, auth.OAuthError{
				Code:        "invalid_client_metadata",
				Description: err.Error(),
			})
			return
		}
		h.logger.Error("mcp oauth client registration failed", "error", err)
		c.JSON(http.StatusInternalServerError, auth.OAuthError{
			Code:        "server_error",
			Description: "failed to register oauth client",
		})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"client_id":                  client.ClientID,
		"client_name":                client.ClientName,
		"redirect_uris":              client.RedirectURIs,
		"token_endpoint_auth_method": client.TokenEndpointAuthMethod,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"client_id_issued_at":        client.CreatedAt.Unix(),
	})
}

func (h *Handler) handleOAuthAuthorize(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	params := auth.MCPOAuthAuthorizeParams{
		ClientID:            c.Query("client_id"),
		RedirectURI:         c.Query("redirect_uri"),
		ResponseType:        c.Query("response_type"),
		Scope:               c.Query("scope"),
		State:               c.Query("state"),
		CodeChallenge:       c.Query("code_challenge"),
		CodeChallengeMethod: c.Query("code_challenge_method"),
		Resource:            c.Query("resource"),
		RequestedIP:         c.ClientIP(),
	}

	authorizeURL, oauthErr, validatedRedirectURI, err := h.authSvc.StartMCPOAuthAuthorize(c.Request.Context(), params, c.Request)
	if validatedRedirectURI == "" {
		// Unverified client_id or redirect_uri: NEVER redirect! Render a direct HTTP 400 error response.
		desc := "invalid authorization request"
		code := "invalid_request"
		if oauthErr != nil {
			code = oauthErr.Code
			desc = oauthErr.Description
		} else if err != nil {
			desc = err.Error()
		}
		if strings.Contains(strings.ToLower(c.GetHeader("Accept")), "application/json") {
			c.JSON(http.StatusBadRequest, auth.OAuthError{Code: code, Description: desc})
			return
		}
		c.Data(http.StatusBadRequest, "text/html; charset=utf-8", []byte(renderOAuthErrorHTML(code, desc)))
		return
	}

	if oauthErr != nil {
		c.Redirect(http.StatusFound, auth.AppendOAuthErrorParams(validatedRedirectURI, *oauthErr, params.State))
		return
	}
	if err != nil {
		h.logger.Error("mcp oauth authorize failed", "error", err)
		c.JSON(http.StatusInternalServerError, auth.OAuthError{
			Code:        "server_error",
			Description: "failed to initiate authorization",
		})
		return
	}

	c.Redirect(http.StatusFound, authorizeURL)
}

func (h *Handler) handleOAuthToken(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")

	if ok, retry := h.authSvc.AllowOAuthTokenRate(c.ClientIP()); !ok {
		c.Header("Retry-After", auth.FormatRetryAfter(retry))
		c.JSON(http.StatusTooManyRequests, auth.OAuthError{
			Code:        "temporarily_unavailable",
			Description: "too many token requests; try again later",
		})
		return
	}

	form, err := parseOAuthTokenParams(c.Request)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errBodyTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		c.JSON(status, auth.OAuthError{
			Code:        "invalid_request",
			Description: err.Error(),
		})
		return
	}

	switch strings.TrimSpace(form.GrantType) {
	case "authorization_code":
		h.handleOAuthAuthCodeGrant(c, form)
	case "refresh_token":
		h.handleOAuthRefreshGrant(c, form)
	default:
		c.JSON(http.StatusBadRequest, auth.OAuthError{
			Code:        "unsupported_grant_type",
			Description: "supported grant_type values are authorization_code and refresh_token",
		})
	}
}

func (h *Handler) handleOAuthAuthCodeGrant(c *gin.Context, form oauthTokenParams) {
	pair, oauthErr, err := h.authSvc.ExchangeMCPOAuthCode(
		c.Request.Context(),
		form.ClientID,
		form.Code,
		form.CodeVerifier,
		form.RedirectURI,
		form.Resource,
		c.Request.UserAgent(),
		c.ClientIP(),
	)
	if oauthErr != nil {
		c.JSON(http.StatusBadRequest, oauthErr)
		return
	}
	if err != nil {
		h.logger.Error("mcp oauth code exchange failed", "error", err)
		c.JSON(http.StatusInternalServerError, auth.OAuthError{Code: "server_error", Description: "token exchange failed"})
		return
	}
	writeOAuthTokenResponse(c, pair)
}

func (h *Handler) handleOAuthRefreshGrant(c *gin.Context, form oauthTokenParams) {
	canonical := h.authSvc.CanonicalMCPResourceURL(c.Request)
	if res := strings.TrimSpace(form.Resource); res != "" &&
		auth.NormalizeResourceURI(res) != auth.NormalizeResourceURI(canonical) {
		c.JSON(http.StatusBadRequest, auth.OAuthError{
			Code:        "invalid_target",
			Description: "resource parameter does not match this MCP resource server",
		})
		return
	}
	pair, oauthErr, err := h.authSvc.RefreshMCPOAuthToken(
		c.Request.Context(),
		form.RefreshToken,
		canonical,
		c.Request.UserAgent(),
		c.ClientIP(),
	)
	if oauthErr != nil {
		c.JSON(http.StatusBadRequest, oauthErr)
		return
	}
	if err != nil {
		h.logger.Error("mcp oauth token refresh failed", "error", err)
		c.JSON(http.StatusInternalServerError, auth.OAuthError{Code: "server_error", Description: "token refresh failed"})
		return
	}
	writeOAuthTokenResponse(c, pair)
}

func writeOAuthTokenResponse(c *gin.Context, pair auth.TokenPair) {
	c.JSON(http.StatusOK, gin.H{
		"access_token":  pair.AccessToken,
		"token_type":    "Bearer",
		"expires_in":    pair.ExpiresInSec,
		"refresh_token": pair.RefreshToken,
		"scope":         strings.Join(auth.CapabilityStrings(pair.Actor.Capabilities), " "),
	})
}

type oauthTokenParams struct {
	GrantType    string `json:"grant_type"`
	ClientID     string `json:"client_id"`
	Code         string `json:"code"`
	CodeVerifier string `json:"code_verifier"`
	RedirectURI  string `json:"redirect_uri"`
	RefreshToken string `json:"refresh_token"`
	Resource     string `json:"resource"`
}

func parseOAuthTokenParams(r *http.Request) (oauthTokenParams, error) {
	raw, err := readLimitedBody(r.Body, maxOAuthBodyBytes)
	if err != nil {
		return oauthTokenParams{}, err
	}
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "application/json") {
		var p oauthTokenParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return oauthTokenParams{}, errors.New("invalid JSON token request body")
		}
		return p, nil
	}
	// Default: RFC 6749 application/x-www-form-urlencoded.
	vals, err := url.ParseQuery(string(raw))
	if err != nil {
		return oauthTokenParams{}, errors.New("invalid form-encoded token request body")
	}
	return oauthTokenParams{
		GrantType:    vals.Get("grant_type"),
		ClientID:     vals.Get("client_id"),
		Code:         vals.Get("code"),
		CodeVerifier: vals.Get("code_verifier"),
		RedirectURI:  vals.Get("redirect_uri"),
		RefreshToken: vals.Get("refresh_token"),
		Resource:     vals.Get("resource"),
	}, nil
}

func renderOAuthErrorHTML(code, description string) string {
	return fmt.Sprintf(
		`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>OAuth Error</title></head><body><h1>Authorization Error (%s)</h1><p>%s</p></body></html>`,
		html.EscapeString(code),
		html.EscapeString(description),
	)
}
