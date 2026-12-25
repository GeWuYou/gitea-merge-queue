package main

import (
	"context"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"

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

func buildConflictResolver(cfg config.Config, caps forge.Capabilities) resolver.ConflictResolver {
	mode := strings.ToLower(strings.TrimSpace(cfg.ConflictResolver))
	if mode == "lockfile" || (mode == "" && cfg.AutoResolveLockfiles) {
		return resolver.NewDeterministicLockfileResolver(resolver.LockfileResolverConfig{
			Enabled:         true,
			WorkDir:         filepath.Join(cfg.GitCacheDir, "auto-resolve"),
			BaseURL:         normalizeResolverBaseURL(cfg.ForgeURL),
			Token:           cfg.ForgeToken,
			PRRefFormat:     caps.PRRefFormat,
			GitAuthUsername: caps.GitAuthUsername,
		})
	}
	return resolver.NoopResolver{}
}

func normalizeResolverBaseURL(rawURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	for _, suffix := range []string{"/api/v1", "/api/v3", "/api/v4"} {
		trimmed = strings.TrimSuffix(trimmed, suffix)
	}
	if u, err := url.Parse(trimmed); err == nil && strings.EqualFold(u.Host, "api.github.com") {
		return "https://github.com"
	}
	return trimmed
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
	caps := forge.CapabilitiesOf(fc, cfg.ForgeType)
	eng := scheduler.NewEngine(st, fc, pm, buildConflictResolver(cfg, caps), logger).
		WithForgeType(cfg.ForgeType).
		WithForgeURLs(cfg.ForgeURL, cfg.ForgePublicURL).
		WithPRStatusRepos(cfg.PRStatusRepos).
		WithSettingsProvider(settingsMgr).
		WithNotifier(notifier).
		WithGitBuilder(gitops.NewExecBuilder(cfg.GitCacheDir, cfg.ForgeURL, cfg.ForgeToken).
			WithForgeCapabilities(caps))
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
