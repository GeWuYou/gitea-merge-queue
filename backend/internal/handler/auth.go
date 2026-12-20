package handler

import (
	"context"
	"net/http"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/gin-gonic/gin"
)

type dualTokenCookieResponse struct {
	body         generated.LoginResponse
	refreshToken string
	maxAgeSec    int
	req          *http.Request
}

func (r dualTokenCookieResponse) VisitLoginResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	auth.SetRefreshCookie(w, r.req, r.refreshToken, r.maxAgeSec)
	return generated.Login200JSONResponse(r.body).VisitLoginResponse(w)
}

func (r dualTokenCookieResponse) VisitRefreshAuthResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	auth.SetRefreshCookie(w, r.req, r.refreshToken, r.maxAgeSec)
	return generated.RefreshAuth200JSONResponse(r.body).VisitRefreshAuthResponse(w)
}

func (r dualTokenCookieResponse) VisitFinishPasskeyLoginResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	auth.SetRefreshCookie(w, r.req, r.refreshToken, r.maxAgeSec)
	return generated.FinishPasskeyLogin200JSONResponse(r.body).VisitFinishPasskeyLoginResponse(w)
}

type clearAuthCookieResponse struct {
	req   *http.Request
	err401 *generated.ErrorResponse
}

func (r clearAuthCookieResponse) VisitLogoutResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	auth.ClearRefreshCookie(w, r.req)
	return generated.Logout200JSONResponse{Ok: true, Message: "logged out"}.VisitLogoutResponse(w)
}

func (r clearAuthCookieResponse) VisitRefreshAuthResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	auth.ClearRefreshCookie(w, r.req)
	if r.err401 != nil {
		return generated.RefreshAuth401JSONResponse(*r.err401).VisitRefreshAuthResponse(w)
	}
	return generated.RefreshAuth401JSONResponse{
		Code:    "unauthorized",
		Message: "refresh session expired or invalid",
	}.VisitRefreshAuthResponse(w)
}

type rateLimitedLoginResponse struct {
	body       generated.ErrorResponse
	retryAfter string
}

func (r rateLimitedLoginResponse) VisitLoginResponse(w http.ResponseWriter) error {
	w.Header().Set("Retry-After", r.retryAfter)
	return generated.Login429JSONResponse(r.body).VisitLoginResponse(w)
}

func (r rateLimitedLoginResponse) VisitRefreshAuthResponse(w http.ResponseWriter) error {
	w.Header().Set("Retry-After", r.retryAfter)
	return generated.RefreshAuth429JSONResponse(r.body).VisitRefreshAuthResponse(w)
}

func (r rateLimitedLoginResponse) VisitBeginPasskeyLoginResponse(w http.ResponseWriter) error {
	w.Header().Set("Retry-After", r.retryAfter)
	return generated.BeginPasskeyLogin429JSONResponse(r.body).VisitBeginPasskeyLoginResponse(w)
}

func (r rateLimitedLoginResponse) VisitFinishPasskeyLoginResponse(w http.ResponseWriter) error {
	w.Header().Set("Retry-After", r.retryAfter)
	return generated.FinishPasskeyLogin429JSONResponse(r.body).VisitFinishPasskeyLoginResponse(w)
}

func (s *Server) Login(ctx context.Context, request generated.LoginRequestObject) (generated.LoginResponseObject, error) {
	ginCtx, _ := ctx.(*gin.Context)
	var httpReq *http.Request
	var ua, ip string
	if ginCtx != nil {
		httpReq = ginCtx.Request
		ua = ginCtx.Request.UserAgent()
		ip = ginCtx.ClientIP()
		if !s.authSvc.CheckTrustedOrigin(httpReq) {
			return nil, domain.ErrForbidden
		}
		if ok, retry := s.authSvc.AllowLoginRate(ip); !ok {
			return rateLimitedLoginResponse{
				body: generated.ErrorResponse{
					Code:      "rate_limited",
					Message:   "too many login attempts; try again later",
					RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
				},
				retryAfter: auth.FormatRetryAfter(retry),
			}, nil
		}
	}

	if request.Body == nil || !s.authSvc.AdminTokenEnabled() {
		return generated.Login401JSONResponse{
			Code:      "unauthorized",
			Message:   "admin token login is not enabled or missing token",
			RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
		}, nil
	}

	reqCtx := requestContext(ctx)
	pair, err := s.authSvc.LoginWithAdminToken(reqCtx, request.Body.Token, ua, ip)
	if err != nil {
		return generated.Login401JSONResponse{ //nolint:nilerr // oapi-codegen strict handler encodes auth failure as 401 response
			Code:      "unauthorized",
			Message:   "invalid admin token",
			RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
		}, nil
	}
	userProfile := s.actorToUserProfile(reqCtx, pair.Actor)
	caps := auth.CapabilityStrings(pair.Actor.Capabilities)
	return dualTokenCookieResponse{
		body: generated.LoginResponse{
			AuthRequired:  s.AuthRequired(),
			Authenticated: true,
			AccessToken:   pair.AccessToken,
			TokenType:     "Bearer",
			ExpiresIn:     pair.ExpiresInSec,
			User:          userProfile,
			Capabilities:  &caps,
		},
		refreshToken: pair.RefreshToken,
		maxAgeSec:    s.authSvc.RefreshTTLSeconds(),
		req:          httpReq,
	}, nil
}

func (s *Server) RefreshAuth(ctx context.Context, _ generated.RefreshAuthRequestObject) (generated.RefreshAuthResponseObject, error) {
	ginCtx, _ := ctx.(*gin.Context)
	var httpReq *http.Request
	var ua, ip, rawCookie string
	if ginCtx != nil {
		httpReq = ginCtx.Request
		ua = ginCtx.Request.UserAgent()
		ip = ginCtx.ClientIP()
		if !s.authSvc.CheckTrustedOrigin(httpReq) {
			return nil, domain.ErrForbidden
		}
		if ok, retry := s.authSvc.AllowRefreshRate(ip); !ok {
			return rateLimitedLoginResponse{
				body: generated.ErrorResponse{
					Code:      "rate_limited",
					Message:   "too many refresh attempts",
					RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
				},
				retryAfter: auth.FormatRetryAfter(retry),
			}, nil
		}
		rawCookie, _ = ginCtx.Cookie(auth.RefreshCookieName)
	}

	reqCtx := requestContext(ctx)
	pair, err := s.authSvc.Refresh(reqCtx, rawCookie, ua, ip)
	if err != nil {
		if isErr(err, domain.ErrUnauthorized) || isErr(err, domain.ErrTokenReused) {
			code := "unauthorized"
			msg := "refresh token missing, expired, or revoked"
			if isErr(err, domain.ErrTokenReused) {
				code = "token_reused"
				msg = "refresh token replay detected; session family revoked"
			}
			return clearAuthCookieResponse{
				req: httpReq,
				err401: &generated.ErrorResponse{
					Code:      code,
					Message:   msg,
					RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
				},
			}, nil
		}
		return nil, err
	}
	userProfile := s.actorToUserProfile(reqCtx, pair.Actor)
	caps := auth.CapabilityStrings(pair.Actor.Capabilities)
	return dualTokenCookieResponse{
		body: generated.LoginResponse{
			AuthRequired:  s.AuthRequired(),
			Authenticated: true,
			AccessToken:   pair.AccessToken,
			TokenType:     "Bearer",
			ExpiresIn:     pair.ExpiresInSec,
			User:          userProfile,
			Capabilities:  &caps,
		},
		refreshToken: pair.RefreshToken,
		maxAgeSec:    s.authSvc.RefreshTTLSeconds(),
		req:          httpReq,
	}, nil
}

func (s *Server) Logout(ctx context.Context, _ generated.LogoutRequestObject) (generated.LogoutResponseObject, error) {
	ginCtx, _ := ctx.(*gin.Context)
	var httpReq *http.Request
	var rawCookie string
	var actor *auth.Actor
	if ginCtx != nil {
		httpReq = ginCtx.Request
		if !s.authSvc.CheckTrustedOrigin(httpReq) {
			return nil, domain.ErrForbidden
		}
		rawCookie, _ = ginCtx.Cookie(auth.RefreshCookieName)
		actor, _ = s.AuthenticateGin(ginCtx)
	}
	_ = s.authSvc.Logout(requestContext(ctx), rawCookie, actor)
	return clearAuthCookieResponse{req: httpReq}, nil
}

func (s *Server) GetAuthStatus(ctx context.Context, _ generated.GetAuthStatusRequestObject) (generated.GetAuthStatusResponseObject, error) {
	oauthEnabled := s.authSvc.ForgeOAuthEnabled()
	adminEnabled := s.authSvc.AdminTokenEnabled()
	passkeyEnabled := s.authSvc.PasskeyEnabled()
	forgeType := s.forgeType
	if s.authSvc != nil && s.authSvc.ForgeType() != "" {
		forgeType = s.authSvc.ForgeType()
	}
	reqCtx := requestContext(ctx)
	passkeyAvailable := s.authSvc.PasskeyAvailable(reqCtx)
	if !s.AuthRequired() {
		local := s.authSvc.SyntheticLocalAdmin()
		caps := auth.CapabilityStrings(local.Capabilities)
		return generated.GetAuthStatus200JSONResponse{
			AuthRequired:      false,
			Authenticated:     true,
			OauthForgeEnabled: boolPtr(oauthEnabled),
			ForgeType:         strPtrOrNil(forgeType),
			AdminTokenEnabled: boolPtr(adminEnabled),
			PasskeyEnabled:    boolPtr(passkeyEnabled),
			PasskeyAvailable:  boolPtr(passkeyAvailable),
			User:              s.actorToUserProfile(reqCtx, local),
			Capabilities:      &caps,
		}, nil
	}

	var actor *auth.Actor
	if ginCtx, ok := ctx.(*gin.Context); ok {
		actor, _ = s.AuthenticateGin(ginCtx)
	} else {
		actor = auth.ActorFromContext(ctx)
	}
	if actor == nil {
		empty := []string{}
		return generated.GetAuthStatus200JSONResponse{
			AuthRequired:      true,
			Authenticated:     false,
			OauthForgeEnabled: boolPtr(oauthEnabled),
			ForgeType:         strPtrOrNil(forgeType),
			AdminTokenEnabled: boolPtr(adminEnabled),
			PasskeyEnabled:    boolPtr(passkeyEnabled),
			PasskeyAvailable:  boolPtr(passkeyAvailable),
			Capabilities:      &empty,
		}, nil
	}
	caps := auth.CapabilityStrings(actor.Capabilities)
	return generated.GetAuthStatus200JSONResponse{
		AuthRequired:      true,
		Authenticated:     true,
		OauthForgeEnabled: boolPtr(oauthEnabled),
		ForgeType:         strPtrOrNil(forgeType),
		AdminTokenEnabled: boolPtr(adminEnabled),
		PasskeyEnabled:    boolPtr(passkeyEnabled),
		PasskeyAvailable:  boolPtr(passkeyAvailable),
		User:              s.actorToUserProfile(reqCtx, *actor),
		Capabilities:      &caps,
	}, nil
}

func (s *Server) actorToUserProfile(ctx context.Context, a auth.Actor) *generated.UserProfile {
	if a.UserID > 0 {
		if u, err := s.store.GetUserByID(ctx, a.UserID); err == nil && u != nil {
			p := s.toUserProfileDTO(*u)
			return &p
		}
	}
	display := a.DisplayName
	if display == "" {
		display = a.Username
	}
	avatar := a.AvatarURL
	if s.authSvc != nil {
		avatar = s.authSvc.RewritePublicURL(avatar)
	}
	return &generated.UserProfile{
		ID:          int(a.UserID),
		Username:    a.Username,
		DisplayName: display,
		AvatarURL:   strPtrOrNil(avatar),
		Source:      a.AuthMethod,
		Role:        generated.UserRole(a.Role),
		Disabled:    false,
	}
}
