// Package handler implements MergeRail strict OpenAPI HTTP handlers and the in-process MCP backend.
package handler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/notify"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/realtime"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/settings"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/updater"
	"github.com/gin-gonic/gin"
)

// SessionCookieName is the HTTP cookie name storing the rotating refresh token.
const SessionCookieName = auth.RefreshCookieName

// RuntimeInfo carries read-only deployment metadata surfaced in admin /settings diagnostics.
type RuntimeInfo struct {
	PublicURL        string
	ForgeURL         string
	ForgePublicURL   string
	SQLitePath       string
	EnvPRStatusRepos []string
}

// WebhookReplayer re-processes a recorded inbound webhook delivery payload.
type WebhookReplayer interface {
	ReplayDelivery(ctx context.Context, delivery domain.WebhookDelivery) error
}

// Server implements generated.StrictServerInterface backed by domain services.
type Server struct {
	version            string
	forgeType          string
	forgeURL           string
	store              store.Store
	policy             *policy.Manager
	engine             *scheduler.Engine
	runnerMon          scheduler.RunnerSnapshotProvider
	updater            *updater.Service
	authSvc            *auth.Service
	settings           *settings.Manager
	notifier           *notify.WebhookNotifier
	realtime           *realtime.Broker
	webhookReplayer    WebhookReplayer
	streamHeartbeat    time.Duration
	streamWriteTimeout time.Duration
	runtimeInfo        RuntimeInfo
	cursorKeyOnce      sync.Once
	cursorKey          []byte
}

var _ generated.StrictServerInterface = (*Server)(nil)

// NewServer constructs the strict API handler.
func NewServer(version, forgeURL, adminToken string, st store.Store, pm *policy.Manager, eng *scheduler.Engine, upd *updater.Service) *Server {
	if upd == nil {
		upd = updater.NewService(updater.Options{
			Build:        updater.BuildInfo{Version: version, GitCommit: "unknown", BuildTime: "unknown"},
			CheckEnabled: false,
			ExecutorMode: "disabled",
		})
	}
	authSvc, _ := auth.NewService(context.Background(), st, auth.Options{
		AdminToken: strings.TrimSpace(adminToken),
		ForgeType:  forge.TypeGitea,
		ForgeURL:   forgeURL,
	})
	var settingsMgr *settings.Manager
	if st != nil {
		settingsMgr, _ = settings.NewManager(context.Background(), st, domain.DefaultSystemSettings())
	}
	notifier := notify.NewWebhookNotifier(nil, nil)
	if st != nil {
		notifier.WithStore(st)
	}
	if settingsMgr != nil {
		notifier.ApplySettings(settingsMgr.Current())
		settingsMgr.OnChange(notifier.ApplySettings)
	}
	return &Server{
		version:            version,
		forgeType:          forge.TypeGitea,
		forgeURL:           forgeURL,
		store:              st,
		policy:             pm,
		engine:             eng,
		updater:            upd,
		authSvc:            authSvc,
		settings:           settingsMgr,
		notifier:           notifier,
		streamHeartbeat:    25 * time.Second,
		streamWriteTimeout: 10 * time.Second,
		runtimeInfo: RuntimeInfo{
			ForgeURL: forgeURL,
		},
	}
}

// WithSettingsManager injects the shared runtime system settings manager.
func (s *Server) WithSettingsManager(m *settings.Manager) *Server {
	if m != nil {
		s.settings = m
	}
	return s
}

// WithNotifier injects the shared outbound webhook notifier.
func (s *Server) WithNotifier(n *notify.WebhookNotifier) *Server {
	if n != nil {
		s.notifier = n
	}
	return s
}

// WithRealtimeBroker injects the in-process SSE topic invalidation broker.
func (s *Server) WithRealtimeBroker(b *realtime.Broker) *Server {
	s.realtime = b
	return s
}

// WithRunnerMonitor injects the cached live Forge runner topology monitor.
func (s *Server) WithRunnerMonitor(m scheduler.RunnerSnapshotProvider) *Server {
	s.runnerMon = m
	return s
}

// WithWebhookReplayer injects the inbound webhook handler used to replay dead-letter deliveries.
func (s *Server) WithWebhookReplayer(r WebhookReplayer) *Server {
	s.webhookReplayer = r
	return s
}

// WithStreamHeartbeat overrides the SSE heartbeat interval (primarily for tests).
func (s *Server) WithStreamHeartbeat(d time.Duration) *Server {
	if d > 0 {
		s.streamHeartbeat = d
	}
	return s
}

// WithStreamWriteTimeout overrides the per-frame SSE write deadline (default 10s).
func (s *Server) WithStreamWriteTimeout(d time.Duration) *Server {
	if d > 0 {
		s.streamWriteTimeout = d
	}
	return s
}

// WithRuntimeInfo configures read-only deployment info shown in admin /settings diagnostics.
func (s *Server) WithRuntimeInfo(info RuntimeInfo) *Server {
	s.runtimeInfo = info
	return s
}

// WithForgeType sets the normalized forge type ("gitea" or "forgejo") reported in API responses.
func (s *Server) WithForgeType(forgeType string) *Server {
	if normalized, err := forge.ParseType(forgeType); err == nil {
		s.forgeType = normalized
	}
	return s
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

// GetHealth returns the liveness probe status and server build version.
func (s *Server) GetHealth(_ context.Context, _ generated.GetHealthRequestObject) (generated.GetHealthResponseObject, error) {
	return generated.GetHealth200JSONResponse{
		Status:  "ok",
		Version: s.version,
	}, nil
}

// GetReady verifies database and forge connectivity for readiness probes.
func (s *Server) GetReady(ctx context.Context, _ generated.GetReadyRequestObject) (generated.GetReadyResponseObject, error) {
	ctx = requestContext(ctx)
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
		return generated.GetReady503JSONResponse(buildErrorResponse(ctx, "not_ready", "database or forge connectivity check failed")), nil
	}
	return generated.GetReady200JSONResponse{
		Status:   "ready",
		DBOk:     dbOK,
		ForgeOk:  forgeOK,
		BotLogin: bot.Login,
	}, nil
}

// ValidateAdminToken checks a supplied token against MERGERAIL_ADMIN_TOKEN in constant time.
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

// AuthenticateGin resolves the request Actor via Bearer JWT, Service API Token, or legacy MERGERAIL_ADMIN_TOKEN.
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
		return auth.WithClientIP(gc.Request.Context(), gc.ClientIP())
	}
	return ctx
}

// authorize verifies the current context actor holds required capability (auto-allowing synthetic admin when auth disabled).
func (s *Server) authorize(ctx context.Context, required auth.Capability) (*auth.Actor, error) {
	actor := auth.ActorFromContext(ctx)
	if actor == nil && !s.AuthRequired() && s.authSvc != nil {
		local := s.authSvc.SyntheticLocalAdmin()
		actor = &local
	}
	if err := auth.Authorize(actor, required); err != nil {
		return nil, err
	}
	return actor, nil
}

// authorizeRepo verifies required capability and that the caller's allowed_repos scope permits repoFullName.
func (s *Server) authorizeRepo(ctx context.Context, required auth.Capability, repoFullName string) (*auth.Actor, error) {
	actor, err := s.authorize(ctx, required)
	if err != nil {
		return nil, err
	}
	if repo := strings.TrimSpace(repoFullName); repo != "" && !actor.AllowsRepo(repo) {
		return nil, fmt.Errorf("%w: credential is not permitted to access repository %s", domain.ErrForbidden, repo)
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
