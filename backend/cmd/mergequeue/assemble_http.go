package main

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/auth"
	"github.com/GeWuYou/gitea-merge-queue/internal/config"
	"github.com/GeWuYou/gitea-merge-queue/internal/handler"
	"github.com/GeWuYou/gitea-merge-queue/internal/httpresponse"
	"github.com/GeWuYou/gitea-merge-queue/internal/metrics"
	"github.com/GeWuYou/gitea-merge-queue/internal/policy"
	"github.com/GeWuYou/gitea-merge-queue/internal/router"
	"github.com/GeWuYou/gitea-merge-queue/internal/scheduler"
	"github.com/GeWuYou/gitea-merge-queue/internal/store"
	"github.com/GeWuYou/gitea-merge-queue/internal/updater"
	"github.com/GeWuYou/gitea-merge-queue/internal/webhook"
	"github.com/GeWuYou/gitea-merge-queue/internal/webui"
)

func assembleHTTP(
	cfg config.Config,
	st store.Store,
	pm *policy.Manager,
	eng *scheduler.Engine,
	errWriter *httpresponse.Writer,
	logger *slog.Logger,
) *http.Server {
	upd := updater.NewService(updater.Options{
		Build: updater.BuildInfo{
			Version:   version,
			GitCommit: gitCommit,
			BuildTime: buildTime,
		},
		CheckEnabled:  cfg.UpdateCheckEnabled,
		Repo:          cfg.UpdateRepo,
		Channel:       cfg.UpdateChannel,
		GitHubToken:   cfg.UpdateGitHubToken,
		ExecutorURL:   cfg.UpdateExecutorURL,
		ExecutorToken: cfg.UpdateExecutorToken,
		ExecutorMode:  cfg.UpdateExecutorMode,
		StateDir:      cfg.UpdateStateDir,
		Store:         st,
		Logger:        logger,
	})
	authSvc, authErr := auth.NewService(context.Background(), st, auth.Options{
		AdminToken:             cfg.AdminToken,
		JWTSecret:              cfg.JWTSecret,
		PublicURL:              cfg.PublicURL,
		GiteaURL:               cfg.GiteaURL,
		GiteaPublicURL:         cfg.GiteaPublicURL,
		GiteaOAuthClientID:     cfg.GiteaOAuthClientID,
		GiteaOAuthClientSecret: cfg.GiteaOAuthClientSecret,
		TrustedOrigins:         cfg.TrustedOrigins,
		AccessTokenTTL:         time.Duration(cfg.AccessTokenTTLMin) * time.Minute,
		RefreshTokenTTL:        time.Duration(cfg.RefreshTokenTTLDays) * 24 * time.Hour,
	})
	if authErr != nil {
		logger.Error("failed to initialize auth service", "error", authErr)
	}
	apiSrv := handler.NewServer(version, cfg.GiteaURL, cfg.AdminToken, st, pm, eng, upd).WithAuthService(authSvc)
	wh := webhook.NewHandler(cfg.WebhookSecret, engineWebhookBridge{engine: eng}, errWriter, logger).WithRecorder(st)
	var webHandler http.Handler
	if cfg.WebEnabled {
		webHandler = webui.NewHandler()
	}
	var metricsHandler = metrics.NewHandler(version, st, pm, eng)
	ginEngine := router.New(apiSrv, wh, errWriter, router.Options{
		WebEnabled:     cfg.WebEnabled,
		WebHandler:     webHandler,
		MetricsEnabled: cfg.MetricsEnabled,
		MetricsHandler: metricsHandler,
	})
	return &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           ginEngine,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}
