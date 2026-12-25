// Command mergeraild starts the MergeRail daemon and embedded React console.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "time/tzdata"

	"github.com/GeWuYou/mergerail/internal/backupfile"
	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/notify"
	"github.com/GeWuYou/mergerail/internal/realtime"
	"github.com/GeWuYou/mergerail/internal/settings"
	"github.com/gin-gonic/gin"
)

var (
	version   = "dev"
	gitCommit = "unknown"
	buildTime = "unknown"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe local /api/v1/health endpoint and exit")
	showVersion := flag.Bool("version", false, "print build version and exit")
	restoreBackup := flag.String("restore-backup", "", "verify and restore SQLite database from backup file, then exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}
	if *healthcheck {
		os.Exit(runHealthcheck())
	}
	if path := strings.TrimSpace(*restoreBackup); path != "" {
		os.Exit(runRestoreBackup(path))
	}

	if strings.TrimSpace(os.Getenv("GIN_MODE")) == "" {
		gin.SetMode(gin.ReleaseMode)
	}

	cfg, err := config.Load()
	if err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("invalid configuration", "error", err)
		os.Exit(1)
	}
	logger := diagnostics.NewLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, fc, errWriter, err := assembleInfra(ctx, cfg, logger)
	if err != nil {
		logger.Error("initialize infrastructure failed", "error", err)
		os.Exit(1)
	}
	defer func() { _ = st.Close() }()

	rtBroker := realtime.NewBroker()
	observedStore := realtime.ObserveStore(st, rtBroker)

	settingsMgr, err := settings.NewManager(ctx, observedStore, buildSettingsDefaults(cfg))
	if err != nil {
		logger.Error("initialize system settings failed", "error", err)
		os.Exit(1)
	}
	diagnostics.SetLevel(settingsMgr.Current().LogLevel)
	settingsMgr.OnChange(func(s domain.SystemSettings) {
		diagnostics.SetLevel(s.LogLevel)
		rtBroker.Publish(realtime.TopicSettings, realtime.TopicOverview)
	})

	notifier := notify.NewWebhookNotifier(logger, nil).WithStore(observedStore)
	notifier.ApplySettings(settingsMgr.Current())
	settingsMgr.OnChange(notifier.ApplySettings)
	notifier.Start(ctx)
	defer notifier.Close()

	pm, eng, runnerMon, err := assembleQueue(ctx, cfg, observedStore, fc, settingsMgr, notifier, logger)
	if err != nil {
		logger.Error("initialize queue engine failed", "error", err)
		os.Exit(1)
	}
	pm.Subscribe(func() {
		rtBroker.Publish(realtime.TopicPolicies, realtime.TopicOverview, realtime.TopicRepos, realtime.TopicQueues)
	})
	eng.Start(ctx)
	runnerMon.Start(ctx)

	httpSrv, wh, err := assembleHTTP(ctx, cfg, observedStore, pm, eng, runnerMon, settingsMgr, notifier, rtBroker, errWriter, logger)
	if err != nil {
		logger.Error("initialize http server failed", "error", err)
		os.Exit(1)
	}
	runHTTPServer(ctx, httpSrv, cfg, rtBroker, logger)
	drainBackgroundWorkers(wh, eng, runnerMon, notifier, logger)
}

func drainBackgroundWorkers(
	wh interface{ Shutdown(context.Context) error },
	eng interface{ Wait(context.Context) error },
	runnerMon interface{ Wait(context.Context) error },
	notifier *notify.WebhookNotifier,
	logger *slog.Logger,
) {
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer drainCancel()
	if wh != nil {
		if err := wh.Shutdown(drainCtx); err != nil {
			logger.Warn("graceful webhook command drain timeout", "error", err)
		}
	}
	if err := eng.Wait(drainCtx); err != nil {
		logger.Warn("graceful scheduler drain timeout", "error", err)
	}
	if err := runnerMon.Wait(drainCtx); err != nil {
		logger.Warn("graceful runner monitor drain timeout", "error", err)
	}
	notifier.Close()
	if err := notifier.Wait(drainCtx); err != nil {
		logger.Warn("graceful notifier drain timeout", "error", err)
	}
}

func buildSettingsDefaults(cfg config.Config) domain.SystemSettings {
	defaults := domain.DefaultSystemSettings()
	defaults.AccessTokenTTLMin = cfg.AccessTokenTTLMin
	defaults.RefreshTokenTTLDays = cfg.RefreshTokenTTLDays
	defaults.WebAuthnEnabled = cfg.WebAuthnEnabled
	defaults.LogLevel = cfg.LogLevel
	defaults.UpdateCheckEnabled = cfg.UpdateCheckEnabled
	defaults.UpdateCleanupOldArtifacts = cfg.UpdateCleanupEnabled
	if cfg.UpdateChannel == "beta" {
		defaults.UpdateChannel = "prerelease"
	} else {
		defaults.UpdateChannel = "stable"
	}
	return defaults
}

func runHTTPServer(
	ctx context.Context,
	httpSrv *http.Server,
	cfg config.Config,
	rtBroker *realtime.Broker,
	logger *slog.Logger,
) {
	errCh := make(chan error, 1)
	go func() {
		logger.Info("mergeraild listening",
			"addr", cfg.HTTPAddr,
			"forge_type", cfg.ForgeType,
			"version", version,
			"web_enabled", cfg.WebEnabled,
		)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutting down mergeraild")
	case srvErr := <-errCh:
		if srvErr != nil {
			logger.Error("http server exited unexpectedly", "error", srvErr)
			os.Exit(1)
		}
	}

	// Close active SSE streams before shutting down HTTP so long-lived clients never stall Shutdown.
	rtBroker.Close()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("graceful http shutdown error", "error", err)
	}
}

func runRestoreBackup(backupPath string) int {
	logger := diagnostics.NewLogger(strings.ToLower(strings.TrimSpace(os.Getenv("MERGERAIL_LOG_LEVEL"))))
	targetDB := strings.TrimSpace(os.Getenv("MERGERAIL_SQLITE_PATH"))
	if targetDB == "" {
		targetDB = "./data/mergerail.db"
	}
	safetyPath, err := backupfile.RestoreBackup(backupPath, targetDB)
	if err != nil {
		logger.Error("restore backup failed", "backup_path", backupPath, "target_db", targetDB, "error", err)
		return 1
	}
	logger.Info("restored sqlite database from backup",
		"backup_path", backupPath,
		"target_db", targetDB,
		"safety_backup", safetyPath,
	)
	return 0
}

func runHealthcheck() int {
	addr := strings.TrimSpace(os.Getenv("MERGERAIL_HTTP_ADDR"))
	if addr == "" {
		addr = ":8090"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		port = "8090"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s/api/v1/health", net.JoinHostPort(host, port)), nil) //nolint:gosec // G704: local loopback healthcheck targeting MERGERAIL_LISTEN_ADDR
	if err != nil {
		return 1
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req) //nolint:gosec // G704: local loopback healthcheck targeting MERGERAIL_LISTEN_ADDR
	if err != nil {
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
