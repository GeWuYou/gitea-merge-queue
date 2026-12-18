package handler

import (
	"context"
	"net/http"

	"github.com/GeWuYou/gitea-merge-queue/internal/api/generated"
	"github.com/GeWuYou/gitea-merge-queue/internal/diagnostics"
	"github.com/gin-gonic/gin"
)

type loginCookieResponse struct {
	body  generated.AuthStatusResponse
	token string
	clear bool
}

func (r loginCookieResponse) VisitLoginResponse(w http.ResponseWriter) error {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    r.token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   86400 * 7,
	})
	return generated.Login200JSONResponse(r.body).VisitLoginResponse(w)
}

func (r loginCookieResponse) VisitLogoutResponse(w http.ResponseWriter) error {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	return generated.Logout200JSONResponse{Ok: true, Message: "logged out"}.VisitLogoutResponse(w)
}

func (s *Server) Login(ctx context.Context, request generated.LoginRequestObject) (generated.LoginResponseObject, error) {
	if request.Body == nil || !s.ValidateAdminToken(request.Body.Token) {
		return generated.Login401JSONResponse{
			Code:      "unauthorized",
			Message:   "invalid admin token",
			RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
		}, nil
	}
	return loginCookieResponse{
		body: generated.AuthStatusResponse{
			AuthRequired:  s.AuthRequired(),
			Authenticated: true,
		},
		token: request.Body.Token,
	}, nil
}

func (s *Server) Logout(_ context.Context, _ generated.LogoutRequestObject) (generated.LogoutResponseObject, error) {
	return loginCookieResponse{clear: true}, nil
}

func (s *Server) GetAuthStatus(ctx context.Context, _ generated.GetAuthStatusRequestObject) (generated.GetAuthStatusResponseObject, error) {
	authenticated := !s.AuthRequired()
	if ginCtx, ok := ctx.(*gin.Context); ok {
		authenticated = s.RequestAuthenticated(ginCtx)
	}
	return generated.GetAuthStatus200JSONResponse{
		AuthRequired:  s.AuthRequired(),
		Authenticated: authenticated,
	}, nil
}
