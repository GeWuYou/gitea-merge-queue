package main

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/GeWuYou/gitea-merge-queue/internal/config"
	"github.com/GeWuYou/gitea-merge-queue/internal/handler"
	"github.com/GeWuYou/gitea-merge-queue/internal/httpresponse"
	"github.com/GeWuYou/gitea-merge-queue/internal/policy"
	"github.com/GeWuYou/gitea-merge-queue/internal/router"
	"github.com/GeWuYou/gitea-merge-queue/internal/scheduler"
	"github.com/GeWuYou/gitea-merge-queue/internal/store"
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
	apiSrv := handler.NewServer(version, cfg.GiteaURL, cfg.AdminToken, st, pm, eng)
	wh := webhook.NewHandler(cfg.WebhookSecret, engineWebhookBridge{engine: eng}, errWriter, logger)
	var webHandler http.Handler
	if cfg.WebEnabled {
		webHandler = webui.NewHandler()
	}
	ginEngine := router.New(apiSrv, wh, errWriter, router.Options{
		WebEnabled: cfg.WebEnabled,
		WebHandler: webHandler,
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
