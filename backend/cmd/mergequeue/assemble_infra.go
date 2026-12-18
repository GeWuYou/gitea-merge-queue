package main

import (
	"context"
	"log/slog"

	"github.com/GeWuYou/gitea-merge-queue/internal/config"
	"github.com/GeWuYou/gitea-merge-queue/internal/forge"
	"github.com/GeWuYou/gitea-merge-queue/internal/forge/gitea"
	"github.com/GeWuYou/gitea-merge-queue/internal/httpresponse"
	"github.com/GeWuYou/gitea-merge-queue/internal/store"
	"github.com/GeWuYou/gitea-merge-queue/internal/store/sqlite"
)

func assembleInfra(ctx context.Context, cfg config.Config, logger *slog.Logger) (store.Store, forge.Client, *httpresponse.Writer, error) {
	st, err := sqlite.Open(ctx, cfg.SQLitePath)
	if err != nil {
		return nil, nil, nil, err
	}
	fc := gitea.NewClient(cfg.GiteaURL, cfg.GiteaToken, nil)
	errWriter := httpresponse.NewWriter(logger)
	return st, fc, errWriter, nil
}
