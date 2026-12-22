package main

import (
	"context"
	"log/slog"

	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
	"github.com/GeWuYou/mergerail/internal/notify"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/resolver"
	"github.com/GeWuYou/mergerail/internal/runnermon"
	"github.com/GeWuYou/mergerail/internal/scheduler"
	"github.com/GeWuYou/mergerail/internal/settings"
	"github.com/GeWuYou/mergerail/internal/store"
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
	settingsMgr *settings.Manager,
	notifier *notify.WebhookNotifier,
	logger *slog.Logger,
) (*policy.Manager, *scheduler.Engine, *runnermon.Monitor, error) {
	bootstrap, err := config.LoadBootstrapPolicy(cfg.BootstrapConfig)
	if err != nil {
		return nil, nil, nil, err
	}
	pm, err := policy.NewManager(ctx, st, fc, bootstrap)
	if err != nil {
		return nil, nil, nil, err
	}
	eng := scheduler.NewEngine(st, fc, pm, resolver.NoopResolver{}, logger).
		WithForgeType(cfg.ForgeType).
		WithForgeURLs(cfg.ForgeURL, cfg.ForgePublicURL).
		WithPRStatusRepos(cfg.PRStatusRepos).
		WithSettingsProvider(settingsMgr).
		WithNotifier(notifier).
		WithGitBuilder(gitops.NewExecBuilder(cfg.GitCacheDir, cfg.ForgeURL, cfg.ForgeToken))
	runnerMon := runnermon.New(runnermon.Options{
		ForgeClient:  fc,
		BotUser:      eng.BotUser,
		KnownRepos:   st.ListKnownRepos,
		GlobalPolicy: pm.Global,
		Logger:       logger,
	})
	eng.WithRunnerMonitor(runnerMon)
	return pm, eng, runnerMon, nil
}
