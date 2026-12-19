package main

import (
	"context"
	"log/slog"

	"github.com/GeWuYou/gitea-merge-queue/internal/config"
	"github.com/GeWuYou/gitea-merge-queue/internal/forge"
	"github.com/GeWuYou/gitea-merge-queue/internal/gitops"
	"github.com/GeWuYou/gitea-merge-queue/internal/policy"
	"github.com/GeWuYou/gitea-merge-queue/internal/resolver"
	"github.com/GeWuYou/gitea-merge-queue/internal/scheduler"
	"github.com/GeWuYou/gitea-merge-queue/internal/store"
)

type engineWebhookBridge struct {
	engine *scheduler.Engine
}

func (b engineWebhookBridge) NotifyRepo(owner, repo string) {
	b.engine.NotifyRepo(owner, repo)
}

func (b engineWebhookBridge) BotLogin() string {
	if u, ok := b.engine.BotUser(); ok {
		return u.Login
	}
	return ""
}

func assembleQueue(
	ctx context.Context,
	cfg config.Config,
	st store.Store,
	fc forge.Client,
	logger *slog.Logger,
) (*policy.Manager, *scheduler.Engine, error) {
	bootstrap, err := config.LoadBootstrapPolicy(cfg.BootstrapConfig)
	if err != nil {
		return nil, nil, err
	}
	pm, err := policy.NewManager(ctx, st, fc, bootstrap)
	if err != nil {
		return nil, nil, err
	}
	eng := scheduler.NewEngine(st, fc, pm, resolver.NoopResolver{}, logger).
		WithGitBuilder(gitops.NewExecBuilder(cfg.GitCacheDir, cfg.GiteaURL, cfg.GiteaToken))
	return pm, eng, nil
}
