package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/handler"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/mcphttp"
	"github.com/GeWuYou/mergerail/internal/mcpserver"
	"github.com/GeWuYou/mergerail/internal/metrics"
	"github.com/GeWuYou/mergerail/internal/notify"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/realtime"
	"github.com/GeWuYou/mergerail/internal/router"
	"github.com/GeWuYou/mergerail/internal/runnermon"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/settings"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/updater"
	"github.com/GeWuYou/mergerail/internal/webhook"
	"github.com/GeWuYou/mergerail/internal/webui"
)

func assembleHTTP(
	ctx context.Context,
	cfg config.Config,
	st store.Store,
	pm *policy.Manager,
	eng *scheduler.Engine,
	runnerMon *runnermon.Monitor,
	settingsMgr *settings.Manager,
	notifier *notify.WebhookNotifier,
	rtBroker *realtime.Broker,
	errWriter *httpresponse.Writer,
	logger *slog.Logger,
) (*http.Server, *webhook.Handler, error) {
	upd := assembleUpdater(cfg, st, settingsMgr, notifier, rtBroker, logger)
	if eng != nil && rtBroker != nil {
		eng.WithOnReconciled(func() {
			rtBroker.Publish(realtime.TopicOverview, realtime.TopicAnalytics)
		})
	}
	authSvc, err := assembleAuthService(cfg, st, settingsMgr, logger)
	if err != nil {
		return nil, nil, err
	}
	apiSrv := handler.NewServer(version, cfg.ForgeURL, cfg.AdminToken, st, pm, eng, upd).
		WithForgeType(cfg.ForgeType).
		WithAuthService(authSvc).
		WithSettingsManager(settingsMgr).
		WithNotifier(notifier).
		WithRealtimeBroker(rtBroker).
		WithRunnerMonitor(runnerMon).
		WithRuntimeInfo(handler.RuntimeInfo{
			PublicURL:        cfg.PublicURL,
			ForgeURL:         cfg.ForgeURL,
			ForgePublicURL:   cfg.ForgePublicURL,
			SQLitePath:       cfg.SQLitePath,
			EnvPRStatusRepos: cfg.PRStatusRepos,
		})
	wh := webhook.NewHandler(cfg.WebhookSecret, engineWebhookBridge{engine: eng}, errWriter, logger).
		WithContext(ctx).
		WithRecorder(st).
		WithEventNotifier(notifier).
		WithRepoFilter(func(r string) bool { return pm == nil || pm.Global().IsRepoAllowed(r) }).
		WithCommandHandler(func(cmdCtx context.Context, ev webhook.PRCommentEvent) {
			if eng == nil {
				return
			}
			eng.HandlePRCommentCommand(cmdCtx, scheduler.PRCommentCommandEvent{
				Owner:     ev.Owner,
				Repo:      ev.Repo,
				PRNumber:  ev.PRNumber,
				CommentID: ev.CommentID,
				Author:    ev.Author,
				Body:      ev.Body,
			})
		})
	apiSrv.WithWebhookReplayer(wh)
	var webHandler http.Handler
	if cfg.WebEnabled {
		webHandler = webui.NewHandler()
	}
	metricsHandler := metrics.NewHandlerWithOptions(version, cfg.ForgeType, st, pm, eng, metrics.Options{
		RunnerMonitor: runnerMon,
		SSEStats:      rtBroker,
	})
	mcpSrv := mcpserver.New(handler.NewMCPBackend(apiSrv), version)
	mcpHandler := mcphttp.NewHandler(mcpSrv, apiSrv.AuthService(), logger)
	ginEngine := router.New(apiSrv, wh, errWriter, router.Options{
		WebEnabled:     cfg.WebEnabled,
		WebHandler:     webHandler,
		MetricsEnabled: cfg.MetricsEnabled,
		MetricsHandler: metricsHandler,
		MCPHandler:     mcpHandler,
		TrustedProxies: cfg.TrustedProxies,
	})
	return &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           ginEngine,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}, wh, nil
}

func assembleUpdater(
	cfg config.Config,
	st store.Store,
	settingsMgr *settings.Manager,
	notifier *notify.WebhookNotifier,
	rtBroker *realtime.Broker,
	logger *slog.Logger,
) *updater.Service {
	cleanupEnabled := cfg.UpdateCleanupEnabled
	upd := updater.NewService(updater.Options{
		Build: updater.BuildInfo{
			Version:   version,
			GitCommit: gitCommit,
			BuildTime: buildTime,
		},
		CheckEnabled:        cfg.UpdateCheckEnabled,
		CleanupOldArtifacts: &cleanupEnabled,
		Repo:                cfg.UpdateRepo,
		Channel:             cfg.UpdateChannel,
		GitHubToken:         cfg.UpdateGitHubToken,
		ExecutorURL:         cfg.UpdateExecutorURL,
		ExecutorToken:       cfg.UpdateExecutorToken,
		ExecutorMode:        cfg.UpdateExecutorMode,
		StateDir:            cfg.UpdateStateDir,
		Store:               st,
		Logger:              logger,
	})
	if settingsMgr != nil {
		cur := settingsMgr.Current()
		upd.ApplyRuntimeConfig(cur.UpdateCheckEnabled, cur.UpdateChannel, cur.UpdateCleanupOldArtifacts)
		settingsMgr.OnChange(func(s domain.SystemSettings) {
			upd.ApplyRuntimeConfig(s.UpdateCheckEnabled, s.UpdateChannel, s.UpdateCleanupOldArtifacts)
		})
	}
	if rtBroker != nil {
		upd.WithStatusChangeCallback(func() {
			rtBroker.Publish(realtime.TopicUpdate)
		})
	}
	if notifier != nil || rtBroker != nil {
		upd.WithUpdateAvailableCallback(func(latestVersion, latestTag, releaseURL string) {
			if rtBroker != nil {
				rtBroker.Publish(realtime.TopicUpdate)
			}
			if notifier != nil {
				notifier.Notify(
					domain.NotifyEventUpdateAvailable,
					fmt.Sprintf("New MergeRail release available: %s", latestTag),
					map[string]any{
						"version":     latestVersion,
						"tag":         latestTag,
						"release_url": releaseURL,
					},
				)
			}
		})
	}
	return upd
}

func assembleAuthService(
	cfg config.Config,
	st store.Store,
	settingsMgr *settings.Manager,
	logger *slog.Logger,
) (*auth.Service, error) {
	webAuthnEnabled := cfg.WebAuthnEnabled
	authSvc, authErr := auth.NewService(context.Background(), st, auth.Options{
		AdminToken:             cfg.AdminToken,
		JWTSecret:              cfg.JWTSecret,
		PublicURL:              cfg.PublicURL,
		ForgeType:              cfg.ForgeType,
		ForgeURL:               cfg.ForgeURL,
		ForgePublicURL:         cfg.ForgePublicURL,
		ForgeOAuthClientID:     cfg.ForgeOAuthClientID,
		ForgeOAuthClientSecret: cfg.ForgeOAuthClientSecret,
		TrustedOrigins:         cfg.TrustedOrigins,
		WebAuthnEnabled:        &webAuthnEnabled,
		WebAuthnRPID:           cfg.WebAuthnRPID,
		WebAuthnRPName:         cfg.WebAuthnRPName,
		WebAuthnRPOrigins:      cfg.WebAuthnRPOrigins,
		AccessTokenTTL:         time.Duration(cfg.AccessTokenTTLMin) * time.Minute,
		RefreshTokenTTL:        time.Duration(cfg.RefreshTokenTTLDays) * 24 * time.Hour,
		Logger:                 logger,
	})
	if authErr != nil {
		logger.Error("failed to initialize auth service", "error", authErr)
		return nil, fmt.Errorf("initialize auth service: %w", authErr)
	}
	if authSvc != nil && settingsMgr != nil {
		authSvc.WithSettingsProvider(settingsMgr)
	}
	return authSvc, nil
}
