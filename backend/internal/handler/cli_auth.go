package handler

import (
	"context"
	"net/http"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/gin-gonic/gin"
)

type cliTokenNoStoreResponse struct {
	body generated.CLITokenResponse
}

func (r cliTokenNoStoreResponse) VisitExchangeCLIAuthCodeResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	return generated.ExchangeCLIAuthCode200JSONResponse(r.body).VisitExchangeCLIAuthCodeResponse(w)
}

func (r cliTokenNoStoreResponse) VisitRefreshCLIAuthResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	return generated.RefreshCLIAuth200JSONResponse(r.body).VisitRefreshCLIAuthResponse(w)
}

type cliPollNoStoreResponse struct {
	body generated.CLIAuthPollResponse
}

func (r cliPollNoStoreResponse) VisitPollCLIAuthResponse(w http.ResponseWriter) error {
	w.Header().Set("Cache-Control", "no-store")
	return generated.PollCLIAuth200JSONResponse(r.body).VisitPollCLIAuthResponse(w)
}

type rateLimitedCLIAuthResponse struct {
	body       generated.ErrorResponse
	retryAfter string
}

func (r rateLimitedCLIAuthResponse) VisitStartCLIAuthResponse(w http.ResponseWriter) error {
	w.Header().Set("Retry-After", r.retryAfter)
	return generated.StartCLIAuth429JSONResponse(r.body).VisitStartCLIAuthResponse(w)
}

func (r rateLimitedCLIAuthResponse) VisitExchangeCLIAuthCodeResponse(w http.ResponseWriter) error {
	w.Header().Set("Retry-After", r.retryAfter)
	return generated.ExchangeCLIAuthCode429JSONResponse(r.body).VisitExchangeCLIAuthCodeResponse(w)
}

func (r rateLimitedCLIAuthResponse) VisitPollCLIAuthResponse(w http.ResponseWriter) error {
	w.Header().Set("Retry-After", r.retryAfter)
	return generated.PollCLIAuth429JSONResponse(r.body).VisitPollCLIAuthResponse(w)
}

func (r rateLimitedCLIAuthResponse) VisitRefreshCLIAuthResponse(w http.ResponseWriter) error {
	w.Header().Set("Retry-After", r.retryAfter)
	return generated.RefreshCLIAuth429JSONResponse(r.body).VisitRefreshCLIAuthResponse(w)
}

func (s *Server) StartCLIAuth(ctx context.Context, request generated.StartCLIAuthRequestObject) (generated.StartCLIAuthResponseObject, error) {
	ginCtx, _ := ctx.(*gin.Context)
	var httpReq *http.Request
	var ip string
	if ginCtx != nil {
		httpReq = ginCtx.Request
		ip = ginCtx.ClientIP()
		if ok, retry := s.authSvc.AllowCLIStartRate(ip); !ok {
			return rateLimitedCLIAuthResponse{
				body: generated.ErrorResponse{
					Code:      "rate_limited",
					Message:   "too many CLI authorization attempts; try again later",
					RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
				},
				retryAfter: auth.FormatRetryAfter(retry),
			}, nil
		}
	}
	reqCtx := requestContext(ctx)
	if request.Body == nil {
		return generated.StartCLIAuth400JSONResponse{
			Code:      "invalid_policy",
			Message:   "request body is required",
			RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
		}, nil
	}
	in := auth.CLIAuthStartInput{
		ClientName:    request.Body.ClientName,
		CodeChallenge: request.Body.CodeChallenge,
		RequestedIP:   ip,
	}
	if request.Body.Mode != nil {
		in.Mode = string(*request.Body.Mode)
	}
	if request.Body.LoopbackURI != nil {
		in.LoopbackURI = *request.Body.LoopbackURI
	}
	if request.Body.CodeChallengeMethod != nil {
		in.CodeChallengeMethod = string(*request.Body.CodeChallengeMethod)
	}
	if request.Body.RequestedPreset != nil {
		in.RequestedPreset = *request.Body.RequestedPreset
	}

	res, err := s.authSvc.StartCLIAuth(reqCtx, in, httpReq)
	if err != nil {
		if isErr(err, domain.ErrInvalidPolicy) {
			httpresponse.RecordRejection(reqCtx, "invalid_policy", err)
			return generated.StartCLIAuth400JSONResponse{
				Code:      "invalid_policy",
				Message:   "invalid CLI authorization request parameters",
				RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
			}, nil
		}
		return nil, err
	}
	return generated.StartCLIAuth201JSONResponse{
		RequestID:       res.RequestID,
		UserCode:        res.UserCode,
		DeviceCode:      res.DeviceCode,
		AuthorizeURL:    res.AuthorizeURL,
		ExpiresIn:       res.ExpiresInSec,
		PollIntervalSec: res.PollIntervalSec,
	}, nil
}

func (s *Server) GetCLIAuthRequest(ctx context.Context, request generated.GetCLIAuthRequestRequestObject) (generated.GetCLIAuthRequestResponseObject, error) {
	reqCtx := requestContext(ctx)
	if _, err := s.authorize(ctx, auth.CapDashboardRead); err != nil {
		return nil, err
	}
	req, err := s.authSvc.GetCLIAuthRequest(reqCtx, request.ID)
	if err != nil {
		if isErr(err, domain.ErrNotFound) {
			httpresponse.RecordRejection(reqCtx, "not_found", err)
			return generated.GetCLIAuthRequest404JSONResponse{
				Code:      "not_found",
				Message:   "CLI authorization request not found or expired",
				RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
			}, nil
		}
		return nil, err
	}
	var redirectURI *string
	if req.Mode() == "oauth_redirect" {
		redirectURI = strPtrOrNil(req.LoopbackURI)
	}
	return generated.GetCLIAuthRequest200JSONResponse{
		RequestID:       req.ID,
		UserCode:        req.UserCode,
		ClientName:      req.ClientName,
		RequestedIP:     req.RequestedIP,
		RequestedPreset: strPtrOrNil(req.RequestedPreset),
		Mode:            generated.CLIAuthMode(req.Mode()),
		RedirectURI:     redirectURI,
		OauthResource:   strPtrOrNil(req.OAuthResource),
		Status:          generated.CLIAuthRequestViewStatus(req.Status),
		ExpiresAt:       req.ExpiresAt,
	}, nil
}

func (s *Server) ApproveCLIAuthRequest(ctx context.Context, request generated.ApproveCLIAuthRequestRequestObject) (generated.ApproveCLIAuthRequestResponseObject, error) {
	if ginCtx, ok := ctx.(*gin.Context); ok && ginCtx != nil {
		if !s.authSvc.CheckTrustedOrigin(ginCtx.Request) {
			return nil, domain.ErrForbidden
		}
	}
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, domain.ErrInvalidPolicy
	}
	var scopes []string
	if request.Body.Scopes != nil {
		scopes = *request.Body.Scopes
	}
	expDays := 0
	if request.Body.ExpiresInDays != nil {
		expDays = *request.Body.ExpiresInDays
	}

	reqCtx := requestContext(ctx)
	res, err := s.authSvc.ApproveCLIAuthRequest(reqCtx, request.ID, *actor, auth.Role(request.Body.Role), scopes, expDays)
	if err != nil {
		return nil, err
	}
	return generated.ApproveCLIAuthRequest200JSONResponse{
		Ok:          true,
		Mode:        generated.CLIAuthMode(res.Mode),
		CallbackURL: strPtrOrNil(res.CallbackURL),
	}, nil
}

func (s *Server) DenyCLIAuthRequest(ctx context.Context, request generated.DenyCLIAuthRequestRequestObject) (generated.DenyCLIAuthRequestResponseObject, error) {
	if ginCtx, ok := ctx.(*gin.Context); ok && ginCtx != nil {
		if !s.authSvc.CheckTrustedOrigin(ginCtx.Request) {
			return nil, domain.ErrForbidden
		}
	}
	actor, err := s.authorize(ctx, auth.CapDashboardRead)
	if err != nil {
		return nil, err
	}
	res, err := s.authSvc.DenyCLIAuthRequestWithResult(requestContext(ctx), request.ID, *actor)
	if err != nil {
		return nil, err
	}
	return generated.DenyCLIAuthRequest200JSONResponse{
		Ok:          true,
		Message:     "CLI authorization request denied",
		CallbackURL: strPtrOrNil(res.CallbackURL),
	}, nil
}

func (s *Server) ExchangeCLIAuthCode(ctx context.Context, request generated.ExchangeCLIAuthCodeRequestObject) (generated.ExchangeCLIAuthCodeResponseObject, error) {
	ginCtx, _ := ctx.(*gin.Context)
	var ua, ip string
	if ginCtx != nil {
		ua = ginCtx.Request.UserAgent()
		ip = ginCtx.ClientIP()
		if ok, retry := s.authSvc.AllowCLIExchangeRate(ip); !ok {
			return rateLimitedCLIAuthResponse{
				body: generated.ErrorResponse{
					Code:      "rate_limited",
					Message:   "too many code exchange attempts; try again later",
					RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
				},
				retryAfter: auth.FormatRetryAfter(retry),
			}, nil
		}
	}
	reqCtx := requestContext(ctx)
	if request.Body == nil {
		return generated.ExchangeCLIAuthCode401JSONResponse{
			Code:      "unauthorized",
			Message:   "missing authorization code or code_verifier",
			RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
		}, nil
	}
	pair, err := s.authSvc.ExchangeCLIAuthCode(reqCtx, request.Body.Code, request.Body.CodeVerifier, ua, ip)
	if err != nil {
		if isErr(err, domain.ErrUnauthorized) {
			return generated.ExchangeCLIAuthCode401JSONResponse{
				Code:      "unauthorized",
				Message:   "invalid, expired, or already-consumed authorization code",
				RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
			}, nil
		}
		return nil, err
	}
	return cliTokenNoStoreResponse{body: s.toCLITokenResponse(reqCtx, pair)}, nil
}

func (s *Server) PollCLIAuth(ctx context.Context, request generated.PollCLIAuthRequestObject) (generated.PollCLIAuthResponseObject, error) {
	ginCtx, _ := ctx.(*gin.Context)
	var ua, ip string
	if ginCtx != nil {
		ua = ginCtx.Request.UserAgent()
		ip = ginCtx.ClientIP()
		if ok, retry := s.authSvc.AllowCLIPollRate(ip); !ok {
			return rateLimitedCLIAuthResponse{
				body: generated.ErrorResponse{
					Code:      "rate_limited",
					Message:   "too many poll attempts; slow down",
					RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
				},
				retryAfter: auth.FormatRetryAfter(retry),
			}, nil
		}
	}
	reqCtx := requestContext(ctx)
	if request.Body == nil {
		return generated.PollCLIAuth401JSONResponse{
			Code:      "unauthorized",
			Message:   "missing device_code or code_verifier",
			RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
		}, nil
	}
	res, err := s.authSvc.PollCLIAuth(reqCtx, request.Body.DeviceCode, request.Body.CodeVerifier, ua, ip)
	if err != nil {
		if isErr(err, domain.ErrUnauthorized) {
			return generated.PollCLIAuth401JSONResponse{
				Code:      "unauthorized",
				Message:   "invalid device_code or code_verifier",
				RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
			}, nil
		}
		return nil, err
	}
	out := generated.CLIAuthPollResponse{
		Status: generated.CLIAuthPollResponseStatus(res.Status),
	}
	if res.PollIntervalSec > 0 {
		out.PollIntervalSec = intPtr(res.PollIntervalSec)
	}
	if res.Token != nil {
		tokDTO := s.toCLITokenResponse(reqCtx, *res.Token)
		out.Token = &tokDTO
	}
	return cliPollNoStoreResponse{body: out}, nil
}

func (s *Server) RefreshCLIAuth(ctx context.Context, request generated.RefreshCLIAuthRequestObject) (generated.RefreshCLIAuthResponseObject, error) {
	ginCtx, _ := ctx.(*gin.Context)
	var ua, ip string
	if ginCtx != nil {
		ua = ginCtx.Request.UserAgent()
		ip = ginCtx.ClientIP()
		if ok, retry := s.authSvc.AllowCLIRefreshRate(ip); !ok {
			return rateLimitedCLIAuthResponse{
				body: generated.ErrorResponse{
					Code:      "rate_limited",
					Message:   "too many refresh attempts; try again later",
					RequestID: strPtrOrNil(diagnostics.RequestID(ctx)),
				},
				retryAfter: auth.FormatRetryAfter(retry),
			}, nil
		}
	}
	reqCtx := requestContext(ctx)
	if request.Body == nil {
		return generated.RefreshCLIAuth401JSONResponse{
			Code:      "unauthorized",
			Message:   "missing refresh_token",
			RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
		}, nil
	}
	pair, err := s.authSvc.RefreshCLI(reqCtx, request.Body.RefreshToken, ua, ip)
	if err != nil {
		if isErr(err, domain.ErrUnauthorized) || isErr(err, domain.ErrTokenReused) {
			code := "unauthorized"
			msg := "CLI refresh token missing, expired, invalid, or revoked"
			if isErr(err, domain.ErrTokenReused) {
				code = "token_reused"
				msg = "CLI refresh token replay detected; session family revoked"
			}
			return generated.RefreshCLIAuth401JSONResponse{
				Code:      code,
				Message:   msg,
				RequestID: strPtrOrNil(diagnostics.RequestID(reqCtx)),
			}, nil
		}
		return nil, err
	}
	return cliTokenNoStoreResponse{body: s.toCLITokenResponse(reqCtx, pair)}, nil
}

func (s *Server) toCLITokenResponse(ctx context.Context, pair auth.TokenPair) generated.CLITokenResponse {
	profile := s.actorToUserProfile(ctx, pair.Actor)
	var userDTO generated.UserProfile
	if profile != nil {
		userDTO = *profile
	}
	return generated.CLITokenResponse{
		AccessToken:      pair.AccessToken,
		TokenType:        "Bearer",
		ExpiresIn:        pair.ExpiresInSec,
		RefreshToken:     pair.RefreshToken,
		RefreshExpiresAt: pair.RefreshExpiresAt,
		User:             userDTO,
		Role:             generated.UserRole(pair.Actor.Role),
		Capabilities:     auth.CapabilityStrings(pair.Actor.Capabilities),
	}
}
