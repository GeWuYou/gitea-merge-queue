package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/updater"
)

func (e *Executor) waitForHealthyVersion(ctx context.Context, wantVersion string) error {
	timeout := e.healthTimeout
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	interval := e.pollInterval
	if interval <= 0 {
		interval = time.Second
	}
	deadline := time.Now().Add(timeout)
	wantNorm := updater.NormalizeVersion(wantVersion)
	var lastErr error
	for {
		err := e.probeHealth(ctx, wantNorm)
		if err == nil {
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return fmt.Errorf("health check timed out after %s: %w", timeout, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

func (e *Executor) probeHealth(ctx context.Context, wantNorm string) error {
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, e.healthURL, nil)
	if err != nil {
		return err
	}
	resp, err := e.healthClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&payload); err != nil {
		return err
	}
	if payload.Status != "ok" {
		return fmt.Errorf("unexpected health status %q", payload.Status)
	}
	if got := updater.NormalizeVersion(payload.Version); got != wantNorm {
		return fmt.Errorf("health version %q != target %q", got, wantNorm)
	}
	readyURL := strings.TrimSpace(e.readyURL)
	if readyURL == "" {
		readyURL = deriveReadyURL(e.healthURL)
	}
	if readyURL != "" {
		if err := e.probeReady(ctx, readyURL); err != nil {
			return err
		}
	}
	return nil
}

func (e *Executor) probeReady(ctx context.Context, readyURL string) error {
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, readyURL, nil)
	if err != nil {
		return err
	}
	resp, err := e.healthClient.Do(req)
	if err != nil {
		return fmt.Errorf("ready endpoint: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		// Older servers or custom non-standard health endpoints may not expose /ready.
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ready endpoint HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&payload); err != nil {
		return fmt.Errorf("decode ready response: %w", err)
	}
	if payload.Status != "" && !strings.EqualFold(payload.Status, "ready") {
		return fmt.Errorf("unexpected ready status %q", payload.Status)
	}
	return nil
}

func deriveReadyURL(healthURL string) string {
	raw := strings.TrimSpace(healthURL)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	trimmed := strings.TrimRight(u.Path, "/")
	switch {
	case strings.HasSuffix(trimmed, "/api/v1/health"):
		u.Path = strings.TrimSuffix(trimmed, "/api/v1/health") + "/api/v1/ready"
	case strings.HasSuffix(trimmed, "/health"):
		u.Path = strings.TrimSuffix(trimmed, "/health") + "/ready"
	default:
		return ""
	}
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
