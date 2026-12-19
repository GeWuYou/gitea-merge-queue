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

	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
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
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}
	if *healthcheck {
		os.Exit(runHealthcheck())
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

	pm, eng, err := assembleQueue(ctx, cfg, st, fc, logger)
	if err != nil {
		logger.Error("initialize queue engine failed", "error", err)
		os.Exit(1)
	}
	eng.Start(ctx)

	httpSrv := assembleHTTP(cfg, st, pm, eng, errWriter, logger)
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

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("graceful http shutdown error", "error", err)
	}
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
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://%s/api/v1/health", net.JoinHostPort(host, port)))
	if err != nil {
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
