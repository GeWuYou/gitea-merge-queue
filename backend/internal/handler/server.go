package handler

import (
	"context"
	"crypto/subtle"
	"errors"
	"strings"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/api/generated"
	"github.com/GeWuYou/gitea-merge-queue/internal/diagnostics"
	"github.com/GeWuYou/gitea-merge-queue/internal/policy"
	"github.com/GeWuYou/gitea-merge-queue/internal/scheduler"
	"github.com/GeWuYou/gitea-merge-queue/internal/store"
	"github.com/GeWuYou/gitea-merge-queue/internal/updater"
	"github.com/gin-gonic/gin"
)

const SessionCookieName = "mq_session"

// Server implements generated.StrictServerInterface backed by domain services.
type Server struct {
	version    string
	giteaURL   string
	adminToken string
	store      store.Store
	policy     *policy.Manager
	engine     *scheduler.Engine
	updater    *updater.Service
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
	return &Server{
		version:    version,
		giteaURL:   giteaURL,
		adminToken: strings.TrimSpace(adminToken),
		store:      st,
		policy:     pm,
		engine:     eng,
		updater:    upd,
	}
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
	if s.adminToken == "" {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(candidate)), []byte(s.adminToken)) == 1
}

// AuthRequired reports whether admin token authentication is enabled.
func (s *Server) AuthRequired() bool {
	return s.adminToken != ""
}

// RequestAuthenticated checks Bearer header or HttpOnly session cookie on a Gin context.
func (s *Server) RequestAuthenticated(c *gin.Context) bool {
	if !s.AuthRequired() {
		return true
	}
	if auth := c.GetHeader("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		if s.ValidateAdminToken(strings.TrimSpace(auth[7:])) {
			return true
		}
	}
	if cookie, err := c.Cookie(SessionCookieName); err == nil && cookie != "" {
		if s.ValidateAdminToken(cookie) {
			return true
		}
	}
	return false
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
