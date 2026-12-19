package handler

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/api/generated"
	"github.com/GeWuYou/gitea-merge-queue/internal/auth"
	"github.com/GeWuYou/gitea-merge-queue/internal/diagnostics"
	"github.com/GeWuYou/gitea-merge-queue/internal/domain"
	"github.com/GeWuYou/gitea-merge-queue/internal/policy"
	"github.com/GeWuYou/gitea-merge-queue/internal/scheduler"
	"github.com/GeWuYou/gitea-merge-queue/internal/store"
	"github.com/GeWuYou/gitea-merge-queue/internal/updater"
	"github.com/gin-gonic/gin"
)

const SessionCookieName = auth.RefreshCookieName

// Server implements generated.StrictServerInterface backed by domain services.
type Server struct {
	version  string
	giteaURL string
	store    store.Store
	policy   *policy.Manager
	engine   *scheduler.Engine
	updater  *updater.Service
	authSvc  *auth.Service
}

var _ generated.StrictServerInterface = (*Server)(nil)

// NewServer constructs the strict API handler.
func NewServer(version, giteaURL, adminToken string, st store.Store, pm *policy.Manager, eng *scheduler.Engine, upd *updater.Service) *Server {
	if upd == nil {
		upd = updater.NewService(updater.Options{
			Build:        updater.BuildInfo{Version: version, GitCommit: "unknown", BuildTime: "unknown"},
			CheckEnabled: false,
			ExecutorMode: "disabled",
		})
	}
	authSvc, _ := auth.NewService(context.Background(), st, auth.Options{
		AdminToken: strings.TrimSpace(adminToken),
		GiteaURL:   giteaURL,
	})
	return &Server{
		version:  version,
		giteaURL: giteaURL,
		store:    st,
		policy:   pm,
		engine:   eng,
		updater:  upd,
		authSvc:  authSvc,
	}
}

// WithAuthService injects a configured auth.Service (OAuth2, JWT secret, trusted origins, TTLs).
func (s *Server) WithAuthService(svc *auth.Service) *Server {
	if svc != nil {
		s.authSvc = svc
	}
	return s
}

// AuthService returns the underlying dual-token and RBAC authentication service.
func (s *Server) AuthService() *auth.Service {
	return s.authSvc
}

func (s *Server) GetHealth(_ context.Context, _ generated.GetHealthRequestObject) (generated.GetHealthResponseObject, error) {
	return generated.GetHealth200JSONResponse{
		Status:  "ok",
		Version: s.version,
	}, nil
}

func (s *Server) GetReady(ctx context.Context, _ generated.GetReadyRequestObject) (generated.GetReadyResponseObject, error) {
	dbOK := s.store.Ping(ctx) == nil
	bot, ready := s.engine.BotUser()
	forgeOK := ready
	if !forgeOK {
		if u, err := s.engine.ProbeForge(ctx); err == nil {
			bot = u
			forgeOK = true
		}
	}
	if !dbOK || !forgeOK {
		reqID := diagnostics.RequestID(ctx)
		return generated.GetReady503JSONResponse{
			Code:      "not_ready",
			Message:   "database or gitea connectivity check failed",
			RequestID: strPtrOrNil(reqID),
		}, nil
	}
	return generated.GetReady200JSONResponse{
		Status:   "ready",
		DBOk:     dbOK,
		ForgeOk:  forgeOK,
		BotLogin: bot.Login,
	}, nil
}

// ValidateAdminToken checks a supplied token against MQ_ADMIN_TOKEN in constant time.
func (s *Server) ValidateAdminToken(candidate string) bool {
	if s.authSvc == nil {
		return false
	}
	if !s.authSvc.AuthRequired() {
		return true
	}
	return s.authSvc.ValidateAdminToken(candidate)
}

// AuthRequired reports whether authentication is enabled.
func (s *Server) AuthRequired() bool {
	return s.authSvc != nil && s.authSvc.AuthRequired()
}

// AuthenticateGin resolves the request Actor via Bearer JWT, Service API Token, or legacy MQ_ADMIN_TOKEN.
func (s *Server) AuthenticateGin(c *gin.Context) (*auth.Actor, error) {
	if s.authSvc == nil {
		return nil, domain.ErrUnauthorized
	}
	return s.authSvc.AuthenticateRequest(c)
}

// requestContext unwraps a pooled *gin.Context to its immutable http.Request context
// so database/sql background goroutines never race with Gin's sync.Pool reuse.
func requestContext(ctx context.Context) context.Context {
	if gc, ok := ctx.(*gin.Context); ok && gc != nil && gc.Request != nil {
		return gc.Request.Context()
	}
	return ctx
}

// authorize verifies the current context actor holds required capability (auto-allowing synthetic admin when auth disabled).
func (s *Server) authorize(ctx context.Context, cap auth.Capability) (*auth.Actor, error) {
	actor := auth.ActorFromContext(ctx)
	if actor == nil && !s.AuthRequired() && s.authSvc != nil {
		local := s.authSvc.SyntheticLocalAdmin()
		actor = &local
	}
	if err := auth.Authorize(actor, cap); err != nil {
		return nil, err
	}
	return actor, nil
}

func boolPtr(v bool) *bool {
	return &v
}

func strPtrOrNil(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func intPtr(v int) *int {
	return &v
}

func timePtrOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	cp := t
	return &cp
}

func isErr(err, target error) bool {
	return errors.Is(err, target)
}

func (s *Server) rewritePublicURL(raw string) string {
	if s.authSvc == nil {
		return raw
	}
	return s.authSvc.RewritePublicURL(raw)
}
