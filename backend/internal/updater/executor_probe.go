package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	executorHealthProbeTimeout = 2 * time.Second
	executorHealthCacheTTL     = 60 * time.Second
	executorUnhealthyCacheTTL  = 10 * time.Second
)

type cachedExecutorHealth struct {
	checkedAt time.Time
	healthy   bool
	version   string
	reason    string
}

func writeStatusAtomically(stateDir string, st OperationStatus) error {
	if strings.TrimSpace(stateDir) == "" {
		return nil
	}
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		return fmt.Errorf("create update state dir: %w", err)
	}
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = time.Now().UTC()
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(stateDir, "status.json.*.tmp")
	if err != nil {
		return fmt.Errorf("create temp update status: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("chmod temp update status: %w", err)
	}
	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write temp update status: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("sync temp update status: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp update status: %w", err)
	}
	finalPath := filepath.Join(stateDir, "status.json")
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return fmt.Errorf("commit update status: %w", err)
	}
	cleanupTmp = false
	return nil
}

func deriveExecutorHealthURL(executorURL string) string {
	raw := strings.TrimSpace(executorURL)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	trimmedPath := strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(trimmedPath, "/apply") {
		u.Path = strings.TrimSuffix(trimmedPath, "/apply") + "/health"
	} else {
		u.Path = trimmedPath + "/health"
	}
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func isExecutorHealthCacheFresh(cached *cachedExecutorHealth) bool {
	if cached == nil {
		return false
	}
	ttl := executorHealthCacheTTL
	if !cached.healthy {
		ttl = executorUnhealthyCacheTTL
	}
	return time.Since(cached.checkedAt) < ttl
}

func (s *Service) cachedOrProbeExecutorHealth(ctx context.Context) (healthy bool, version string, reason string) {
	if s.opts.ExecutorMode != "sidecar" || strings.TrimSpace(s.opts.ExecutorURL) == "" {
		return true, "", ""
	}
	s.mu.RLock()
	cached := s.execHealth
	s.mu.RUnlock()
	if isExecutorHealthCacheFresh(cached) {
		return cached.healthy, cached.version, cached.reason
	}

	s.execProbeMu.Lock()
	defer s.execProbeMu.Unlock()

	s.mu.RLock()
	cached = s.execHealth
	s.mu.RUnlock()
	if isExecutorHealthCacheFresh(cached) {
		return cached.healthy, cached.version, cached.reason
	}

	ok, ver, errReason := s.probeExecutorHealth(ctx)
	s.mu.Lock()
	s.execHealth = &cachedExecutorHealth{
		checkedAt: time.Now().UTC(),
		healthy:   ok,
		version:   ver,
		reason:    errReason,
	}
	s.mu.Unlock()
	return ok, ver, errReason
}

func (s *Service) probeExecutorHealth(ctx context.Context) (bool, string, string) {
	healthURL := deriveExecutorHealthURL(s.opts.ExecutorURL)
	if healthURL == "" {
		return false, "", "updater sidecar health URL is invalid"
	}
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, executorHealthProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, healthURL, nil)
	if err != nil {
		return false, "", fmt.Sprintf("updater sidecar health probe request failed: %v", err)
	}
	resp, err := s.opts.HTTPClient.Do(req)
	if err != nil {
		return false, "", fmt.Sprintf("updater sidecar unreachable: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, "", fmt.Sprintf("updater sidecar health probe returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&payload); err != nil {
		return false, "", fmt.Sprintf("updater sidecar health response invalid: %v", err)
	}
	if payload.Status != "" && !strings.EqualFold(payload.Status, "ok") {
		return false, "", fmt.Sprintf("updater sidecar reported unhealthy status %q", payload.Status)
	}
	return true, strings.TrimSpace(payload.Version), ""
}
