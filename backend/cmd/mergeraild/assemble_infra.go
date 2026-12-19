package main

import (
	"context"
	"log/slog"

	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/forge/registry"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func assembleInfra(ctx context.Context, cfg config.Config, logger *slog.Logger) (store.Store, forge.Client, *httpresponse.Writer, error) {
	st, err := sqlite.Open(ctx, cfg.SQLitePath)
	if err != nil {
		return nil, nil, nil, err
	}
	fc, err := registry.NewClient(cfg.ForgeType, cfg.ForgeURL, cfg.ForgeToken, nil)
	if err != nil {
		_ = st.Close()
		return nil, nil, nil, err
	}
	errWriter := httpresponse.NewWriter(logger)
	return st, fc, errWriter, nil
}
