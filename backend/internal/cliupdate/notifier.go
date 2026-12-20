// Package cliupdate implements verified CLI self-updates and background update notifications.
package cliupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/railclient"
	"github.com/GeWuYou/mergerail/internal/updater"
)

const (
	notifierCacheTTL     = 24 * time.Hour
	notifierFetchTimeout = 1500 * time.Millisecond
)

type updateCheckCache struct {
	CheckedAt  time.Time `json:"checked_at"`
	LatestTag  string    `json:"latest_tag"`
	ReleaseURL string    `json:"release_url,omitempty"`
}

// NotifierOptions configures the passive background CLI update checker.
type NotifierOptions struct {
	CurrentVersion    string
	Repo              string
	GitHubToken       string
	GitHubAPIBase     string
	AllowInsecureHTTP bool
	CachePath         string
	IsTTY             bool
	Now               func() time.Time
	HTTPClient        *http.Client
}

// NotifierHandle represents an in-flight or cached background update check.
type NotifierHandle struct {
	currentVersion string
	immediate      string
	ch             <-chan updateCheckCache
	cancel         context.CancelFunc
}

// StartBackgroundCheck starts a zero-blocking 24h-cached update check suitable for interactive CLI commands.
// Returns nil when disabled by environment, non-TTY stderr, CI, or non-SemVer (e.g. dev) builds.
func StartBackgroundCheck(parent context.Context, opts NotifierOptions) *NotifierHandle {
	if strings.TrimSpace(os.Getenv("MERGERAIL_NO_UPDATE_NOTIFIER")) != "" {
		return nil
	}
	if strings.TrimSpace(os.Getenv("CI")) != "" {
		return nil
	}
	if !opts.IsTTY {
		return nil
	}
	if _, ok := updater.ParseSemVer(opts.CurrentVersion); !ok {
		return nil
	}

	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	cachePath := strings.TrimSpace(opts.CachePath)
	if cachePath == "" {
		var err error
		cachePath, err = defaultNotifierCachePath()
		if err != nil {
			return nil
		}
	}

	if cached, ok := readNotifierCache(cachePath); ok && nowFn().Sub(cached.CheckedAt) < notifierCacheTTL {
		return &NotifierHandle{
			currentVersion: opts.CurrentVersion,
			immediate:      formatUpdateNotice(opts.CurrentVersion, cached),
		}
	}

	checkCtx, cancel := context.WithTimeout(parent, notifierFetchTimeout)
	ch := make(chan updateCheckCache, 1)
	go func() {
		defer close(ch)
		fetchOpts := normalizeOptions(Options{
			CurrentVersion:    opts.CurrentVersion,
			Repo:              opts.Repo,
			Channel:           "stable",
			GitHubToken:       opts.GitHubToken,
			GitHubAPIBase:     opts.GitHubAPIBase,
			AllowInsecureHTTP: opts.AllowInsecureHTTP,
			HTTPClient:        opts.HTTPClient,
		})
		if fetchOpts.HTTPClient == nil {
			fetchOpts.HTTPClient = &http.Client{Timeout: notifierFetchTimeout}
		}
		client := buildHTTPClient(fetchOpts)
		rel, err := fetchTargetRelease(checkCtx, client, fetchOpts)
		if err != nil {
			return
		}
		entry := updateCheckCache{
			CheckedAt:  nowFn().UTC(),
			LatestTag:  strings.TrimSpace(rel.TagName),
			ReleaseURL: strings.TrimSpace(rel.HTMLURL),
		}
		_ = writeNotifierCache(cachePath, entry)
		ch <- entry
	}()

	return &NotifierHandle{
		currentVersion: opts.CurrentVersion,
		ch:             ch,
		cancel:         cancel,
	}
}

// WaitNotice returns an update notice if already available, without stalling command exit.
func (h *NotifierHandle) WaitNotice() string {
	if h == nil {
		return ""
	}
	if h.cancel != nil {
		defer h.cancel()
	}
	if h.immediate != "" {
		return h.immediate
	}
	if h.ch == nil {
		return ""
	}
	select {
	case entry, ok := <-h.ch:
		if !ok {
			return ""
		}
		return formatUpdateNotice(h.currentVersion, entry)
	default:
		return ""
	}
}

func formatUpdateNotice(currentVersion string, entry updateCheckCache) string {
	if entry.LatestTag == "" || !updater.IsNewer(currentVersion, entry.LatestTag) {
		return ""
	}
	if entry.ReleaseURL != "" {
		return fmt.Sprintf("A new version of mergerail is available: %s -> %s\nRun `mergerail update` to upgrade (%s)\n",
			currentVersion, entry.LatestTag, entry.ReleaseURL)
	}
	return fmt.Sprintf("A new version of mergerail is available: %s -> %s\nRun `mergerail update` to upgrade\n",
		currentVersion, entry.LatestTag)
}

func defaultNotifierCachePath() (string, error) {
	cfgPath, err := railclient.DefaultConfigPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(cfgPath), "update-check.json"), nil
}

func readNotifierCache(p string) (updateCheckCache, bool) {
	raw, err := os.ReadFile(p) //nolint:gosec // G304: reads user CLI update-check cache path derived from config dir
	if err != nil {
		return updateCheckCache{}, false
	}
	var c updateCheckCache
	if err := json.Unmarshal(raw, &c); err != nil {
		return updateCheckCache{}, false
	}
	if c.CheckedAt.IsZero() {
		return updateCheckCache{}, false
	}
	return c, true
}

func writeNotifierCache(p string, c updateCheckCache) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".update-check-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, p); err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
