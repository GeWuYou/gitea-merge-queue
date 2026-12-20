package updater

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/diagnosticid"
)

const (
	defaultGitHubAPIBase    = "https://api.github.com"
	defaultCacheTTL         = 6 * time.Hour
	defaultCheckCooldown    = 30 * time.Second
	maxReleasesResponseSize = 4 << 20
	maxManifestSize         = 1 << 20
	maxChecksumSize         = 4 << 10
	maxBackupsToKeep        = 5
	inProgressStaleWindow   = 10 * time.Minute
	manifestAssetName       = "release-manifest.json"
	manifestShaAssetName    = "release-manifest.json.sha256"
)

var digestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// BackupStore is the minimal persistence interface needed for pre-update snapshots.
type BackupStore interface {
	Backup(ctx context.Context, destPath string) error
}

// Options configures the Updater service.
type Options struct {
	Build               BuildInfo
	CheckEnabled        bool
	CleanupOldArtifacts *bool
	Repo                string
	Channel       string
	GitHubToken   string
	GitHubAPIBase string
	ExecutorURL   string
	ExecutorToken string
	ExecutorMode  string
	StateDir      string
	BackupDir     string
	Store         BackupStore
	HTTPClient    *http.Client
	Logger        *slog.Logger
	CacheTTL      time.Duration
	CheckCooldown time.Duration
}

type cachedDiscovery struct {
	checkedAt        time.Time
	latestVersion    string
	latestTag        string
	publishedAt      *time.Time
	releaseURL       string
	releaseNotes     string
	imageRef         string
	imageDigest      string
	manifestVerified bool
	checkError       string
}

// Service manages upstream GitHub release discovery, manifest verification, backups, and executor dispatch.
type Service struct {
	opts Options

	mu                  sync.RWMutex
	checkEnabled        bool
	channel             string
	cleanupOldArtifacts bool
	cache             *cachedDiscovery
	onUpdateAvailable func(version, tag, releaseURL string)
	onStatusChanged   func()

	applyMu sync.Mutex
}

// NewService constructs a self-update service.
func NewService(opts Options) *Service {
	if strings.TrimSpace(opts.GitHubAPIBase) == "" {
		opts.GitHubAPIBase = defaultGitHubAPIBase
	}
	opts.GitHubAPIBase = strings.TrimRight(opts.GitHubAPIBase, "/")
	if strings.TrimSpace(opts.Repo) == "" {
		opts.Repo = "GeWuYou/mergerail"
	}
	if opts.Channel != "beta" {
		opts.Channel = "stable"
	}
	if opts.ExecutorMode == "" {
		if strings.TrimSpace(opts.ExecutorURL) != "" {
			opts.ExecutorMode = "sidecar"
		} else {
			opts.ExecutorMode = "disabled"
		}
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 12 * time.Second}
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.CacheTTL <= 0 {
		opts.CacheTTL = defaultCacheTTL
	}
	if opts.CheckCooldown <= 0 {
		opts.CheckCooldown = defaultCheckCooldown
	}
	if opts.BackupDir == "" && opts.StateDir != "" {
		opts.BackupDir = filepath.Join(filepath.Dir(opts.StateDir), "backups")
	}
	cleanupOldArtifacts := true
	if opts.CleanupOldArtifacts != nil {
		cleanupOldArtifacts = *opts.CleanupOldArtifacts
	}
	return &Service{
		opts:                opts,
		checkEnabled:        opts.CheckEnabled,
		channel:             opts.Channel,
		cleanupOldArtifacts: cleanupOldArtifacts,
	}
}

// WithUpdateAvailableCallback registers a hook invoked when upstream discovery detects a newer version.
func (s *Service) WithUpdateAvailableCallback(fn func(version, tag, releaseURL string)) *Service {
	s.mu.Lock()
	s.onUpdateAvailable = fn
	s.mu.Unlock()
	return s
}

// WithStatusChangeCallback registers a hook invoked when update discovery or operation state changes
// (e.g., ForceCheck refresh, Apply state transitions, or runtime update config changes).
func (s *Service) WithStatusChangeCallback(fn func()) *Service {
	s.mu.Lock()
	s.onStatusChanged = fn
	s.mu.Unlock()
	return s
}

func (s *Service) notifyStatusChanged() {
	s.mu.RLock()
	fn := s.onStatusChanged
	s.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// ApplyRuntimeConfig dynamically updates update-check enablement, release channel, and optional cleanup default without restart.
func (s *Service) ApplyRuntimeConfig(checkEnabled bool, channel string, cleanupOldArtifacts ...bool) {
	normChannel := "stable"
	if strings.EqualFold(strings.TrimSpace(channel), "beta") || strings.EqualFold(strings.TrimSpace(channel), "prerelease") {
		normChannel = "beta"
	}
	s.mu.Lock()
	channelChanged := s.channel != normChannel
	changed := s.checkEnabled != checkEnabled || channelChanged
	s.checkEnabled = checkEnabled
	s.channel = normChannel
	if len(cleanupOldArtifacts) > 0 {
		if s.cleanupOldArtifacts != cleanupOldArtifacts[0] {
			changed = true
		}
		s.cleanupOldArtifacts = cleanupOldArtifacts[0]
	}
	if channelChanged {
		s.cache = nil
	}
	s.mu.Unlock()
	if changed {
		s.notifyStatusChanged()
	}
}

// GetInfo returns build metadata, cached (or lazily fetched) upstream release info, and current operation status.
func (s *Service) GetInfo(ctx context.Context, activeHeads int) Info {
	s.mu.RLock()
	enabled := s.checkEnabled
	c := s.cache
	s.mu.RUnlock()
	if enabled {
		if c == nil || time.Since(c.checkedAt) > s.opts.CacheTTL {
			s.refresh(ctx)
		}
	}
	return s.snapshot(activeHeads)
}

// ForceCheck triggers an upstream check unless the short cooldown is still active.
func (s *Service) ForceCheck(ctx context.Context, activeHeads int) Info {
	s.mu.RLock()
	enabled := s.checkEnabled
	c := s.cache
	s.mu.RUnlock()
	refreshed := false
	if enabled {
		if c == nil || time.Since(c.checkedAt) >= s.opts.CheckCooldown {
			s.refresh(ctx)
			refreshed = true
		}
	}
	if refreshed {
		s.notifyStatusChanged()
	}
	return s.snapshot(activeHeads)
}

// ReadStatus reads the persisted update operation status from StateDir/status.json.
func (s *Service) ReadStatus() OperationStatus {
	idle := OperationStatus{
		State:       StateIdle,
		Progress:    0,
		FromVersion: s.opts.Build.Version,
		Message:     "idle",
		UpdatedAt:   time.Now().UTC(),
	}
	if strings.TrimSpace(s.opts.StateDir) == "" {
		return idle
	}
	raw, err := os.ReadFile(filepath.Join(s.opts.StateDir, "status.json"))
	if err != nil {
		return idle
	}
	var st OperationStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return idle
	}
	if st.State == "" {
		st.State = StateIdle
	}
	return st
}

// WriteStatus atomically persists operation status to StateDir/status.json.
func (s *Service) WriteStatus(st OperationStatus) error {
	if strings.TrimSpace(s.opts.StateDir) == "" {
		return nil
	}
	if err := os.MkdirAll(s.opts.StateDir, 0o750); err != nil {
		return fmt.Errorf("create update state dir: %w", err)
	}
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = time.Now().UTC()
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := filepath.Join(s.opts.StateDir, "status.json.tmp")
	finalPath := filepath.Join(s.opts.StateDir, "status.json")
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return fmt.Errorf("write temp update status: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return fmt.Errorf("commit update status: %w", err)
	}
	return nil
}

// Apply verifies target release integrity, backs up SQLite, and dispatches an HMAC-signed request to the executor.
func (s *Service) Apply(ctx context.Context, req ApplyRequest, activeHeads int) (OperationStatus, error) {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()

	if s.opts.ExecutorMode == "disabled" || strings.TrimSpace(s.opts.ExecutorURL) == "" {
		return OperationStatus{}, ErrExecutorDisabled
	}

	// Ensure discovery cache is populated.
	info := s.GetInfo(ctx, activeHeads)
	if !info.ManifestVerified || info.ImageRef == "" || info.ImageDigest == "" {
		return OperationStatus{}, ErrManifestUnverified
	}
	targetVer := strings.TrimSpace(req.TargetVersion)
	if targetVer == "" {
		targetVer = info.LatestVersion
	}
	if NormalizeVersion(targetVer) != NormalizeVersion(info.LatestVersion) {
		return OperationStatus{}, fmt.Errorf("%w: got %q, latest verified is %q", ErrInvalidTarget, targetVer, info.LatestVersion)
	}

	if activeHeads > 0 && !req.ForceWhenBusy {
		return OperationStatus{}, ErrQueueBusy
	}

	curStatus := s.ReadStatus()
	if curStatus.State.IsInProgress() && time.Since(curStatus.UpdatedAt) < inProgressStaleWindow {
		return OperationStatus{}, ErrUpdateInProgress
	}

	now := time.Now().UTC()
	opID, err := newOpID()
	if err != nil {
		return OperationStatus{}, fmt.Errorf("generate update operation id: %w", err)
	}
	status := OperationStatus{
		OperationID:   opID,
		State:         StateBackingUp,
		Progress:      15,
		FromVersion:   s.opts.Build.Version,
		TargetVersion: info.LatestVersion,
		Message:       "Creating WAL-consistent SQLite backup before update",
		StartedAt:     &now,
		UpdatedAt:     now,
	}
	if err := s.WriteStatus(status); err != nil {
		s.opts.Logger.Warn("failed to persist initial update status", "error", err)
	}
	s.notifyStatusChanged()

	var backupPath string
	if s.opts.Store != nil && strings.TrimSpace(s.opts.BackupDir) != "" {
		backupName := fmt.Sprintf("mergerail-pre-%s-%d.db", sanitizeFilename(info.LatestTag), now.Unix())
		backupPath = filepath.Join(s.opts.BackupDir, backupName)
		if err := s.opts.Store.Backup(ctx, backupPath); err != nil {
			status.State = StateFailed
			status.Progress = 100
			status.Error = err.Error()
			status.Message = "SQLite pre-update backup failed"
			status.UpdatedAt = time.Now().UTC()
			_ = s.WriteStatus(status)
			s.notifyStatusChanged()
			return OperationStatus{}, fmt.Errorf("backup sqlite before update: %w", err)
		}
		pruneBackups(s.opts.BackupDir, maxBackupsToKeep)
		status.BackupPath = backupPath
	}

	s.mu.RLock()
	cleanup := s.cleanupOldArtifacts
	s.mu.RUnlock()
	if req.CleanupOldArtifacts != nil {
		cleanup = *req.CleanupOldArtifacts
	}

	payload := ApplyPayload{
		OperationID:         opID,
		FromVersion:         s.opts.Build.Version,
		TargetVersion:       info.LatestVersion,
		TargetTag:           info.LatestTag,
		ImageRef:            info.ImageRef,
		ImageDigest:         info.ImageDigest,
		BackupPath:          backupPath,
		CleanupOldArtifacts: &cleanup,
	}
	if err := s.dispatchToExecutor(ctx, payload); err != nil {
		status.State = StateFailed
		status.Progress = 100
		status.Error = err.Error()
		status.Message = "Failed to hand off update to executor"
		status.UpdatedAt = time.Now().UTC()
		_ = s.WriteStatus(status)
		s.notifyStatusChanged()
		return OperationStatus{}, err
	}

	status.State = StatePulling
	status.Progress = 25
	status.Message = fmt.Sprintf("Handed off update to %s; pulling verified image", info.LatestTag)
	status.UpdatedAt = time.Now().UTC()
	_ = s.WriteStatus(status)
	s.notifyStatusChanged()
	return status, nil
}

func (s *Service) dispatchToExecutor(ctx context.Context, payload ApplyPayload) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.opts.ExecutorURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create executor request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := strings.TrimSpace(s.opts.ExecutorToken); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-MergeRail-Signature", "sha256="+SignPayload(body, tok))
	}
	resp, err := s.opts.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("contact update executor: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("update executor rejected request (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

// SignPayload returns the hex-encoded HMAC-SHA256 signature of body using secret.
func SignPayload(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Service) snapshot(activeHeads int) Info {
	s.mu.RLock()
	c := s.cache
	channel := s.channel
	checkEnabled := s.checkEnabled
	cleanupOldArtifacts := s.cleanupOldArtifacts
	s.mu.RUnlock()

	op := s.ReadStatus()
	info := Info{
		CurrentVersion:      s.opts.Build.Version,
		GitCommit:           s.opts.Build.GitCommit,
		BuildTime:           s.opts.Build.BuildTime,
		Channel:             channel,
		CheckEnabled:        checkEnabled,
		CleanupOldArtifacts: cleanupOldArtifacts,
		ExecutorMode:        s.opts.ExecutorMode,
		ActiveHeads:         activeHeads,
		Operation:           op,
	}
	if c != nil {
		t := c.checkedAt
		info.LastCheckedAt = &t
		info.LatestVersion = c.latestVersion
		info.LatestTag = c.latestTag
		info.PublishedAt = c.publishedAt
		info.ReleaseURL = c.releaseURL
		info.ReleaseNotes = c.releaseNotes
		info.ImageRef = c.imageRef
		info.ImageDigest = c.imageDigest
		info.ManifestVerified = c.manifestVerified
		info.CheckError = c.checkError
		info.UpdateAvailable = IsNewer(s.opts.Build.Version, c.latestVersion)
	}
	executorReady := s.opts.ExecutorMode != "disabled" && strings.TrimSpace(s.opts.ExecutorURL) != ""
	info.CanApply = executorReady && info.ManifestVerified && info.UpdateAvailable
	return info
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Body        string        `json:"body"`
	HTMLURL     string        `json:"html_url"`
	Prerelease  bool          `json:"prerelease"`
	Draft       bool          `json:"draft"`
	PublishedAt time.Time     `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

func (s *Service) refresh(ctx context.Context) {
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	res := &cachedDiscovery{checkedAt: time.Now().UTC()}
	releases, err := s.fetchGitHubReleases(checkCtx)
	if err != nil {
		res.checkError = err.Error()
		s.mu.Lock()
		// Preserve previously discovered metadata if transient fetch failed.
		if s.cache != nil && s.cache.latestVersion != "" {
			prev := *s.cache
			prev.checkedAt = res.checkedAt
			prev.checkError = err.Error()
			s.cache = &prev
		} else {
			s.cache = res
		}
		s.mu.Unlock()
		return
	}

	s.mu.RLock()
	channel := s.channel
	s.mu.RUnlock()
	best, ok := selectBestRelease(releases, channel)
	if !ok {
		s.mu.Lock()
		s.cache = res
		s.mu.Unlock()
		return
	}

	pubAt := best.PublishedAt.UTC()
	res.latestTag = best.TagName
	res.latestVersion = NormalizeVersion(best.TagName)
	if !pubAt.IsZero() {
		res.publishedAt = &pubAt
	}
	res.releaseURL = best.HTMLURL
	res.releaseNotes = strings.TrimSpace(best.Body)

	if manifest, verified, verifyErr := s.verifyReleaseManifest(checkCtx, best); verified {
		res.manifestVerified = true
		res.imageRef = manifest.Images.Server.Reference
		res.imageDigest = manifest.Images.Server.Digest
	} else if verifyErr != nil {
		s.opts.Logger.Debug("release manifest unavailable or unverified", "tag", best.TagName, "reason", verifyErr)
	}

	s.mu.Lock()
	s.cache = res
	notifyFn := s.onUpdateAvailable
	s.mu.Unlock()

	if notifyFn != nil && res.latestVersion != "" && IsNewer(s.opts.Build.Version, res.latestVersion) {
		notifyFn(res.latestVersion, res.latestTag, res.releaseURL)
	}
}

func (s *Service) fetchGitHubReleases(ctx context.Context) ([]githubRelease, error) {
	url := fmt.Sprintf("%s/repos/%s/releases?per_page=15", s.opts.GitHubAPIBase, s.opts.Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mergerail/"+s.opts.Build.Version)
	if tok := strings.TrimSpace(s.opts.GitHubToken); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := s.opts.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch github releases: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github releases returned HTTP %d", resp.StatusCode)
	}
	var releases []githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReleasesResponseSize)).Decode(&releases); err != nil {
		return nil, fmt.Errorf("decode github releases: %w", err)
	}
	return releases, nil
}

func selectBestRelease(releases []githubRelease, channel string) (githubRelease, bool) {
	var best githubRelease
	var bestVer SemVer
	found := false
	for _, r := range releases {
		if r.Draft {
			continue
		}
		if channel == "stable" && r.Prerelease {
			continue
		}
		sv, ok := ParseSemVer(r.TagName)
		if !ok {
			continue
		}
		if channel == "stable" && sv.Prerelease != "" {
			continue
		}
		if !found || Compare(sv, bestVer) > 0 {
			best = r
			bestVer = sv
			found = true
		}
	}
	return best, found
}

func (s *Service) verifyReleaseManifest(ctx context.Context, rel githubRelease) (ReleaseManifest, bool, error) {
	var manifestURL, shaURL string
	for _, a := range rel.Assets {
		switch a.Name {
		case manifestAssetName:
			manifestURL = a.BrowserDownloadURL
		case manifestShaAssetName:
			shaURL = a.BrowserDownloadURL
		}
	}
	if manifestURL == "" || shaURL == "" {
		return ReleaseManifest{}, false, errors.New("manifest assets not present on release")
	}

	manifestBytes, err := s.downloadLimited(ctx, manifestURL, maxManifestSize)
	if err != nil {
		return ReleaseManifest{}, false, err
	}
	shaBytes, err := s.downloadLimited(ctx, shaURL, maxChecksumSize)
	if err != nil {
		return ReleaseManifest{}, false, err
	}
	expectedHash := parseChecksumLine(string(shaBytes))
	if len(expectedHash) != 64 {
		return ReleaseManifest{}, false, errors.New("invalid manifest sha256 asset format")
	}
	actualSum := sha256.Sum256(manifestBytes)
	if !strings.EqualFold(hex.EncodeToString(actualSum[:]), expectedHash) {
		return ReleaseManifest{}, false, errors.New("release-manifest.json sha256 mismatch")
	}

	var m ReleaseManifest
	if err := json.Unmarshal(manifestBytes, &m); err != nil {
		return ReleaseManifest{}, false, fmt.Errorf("parse release manifest: %w", err)
	}
	if m.SchemaVersion != 1 || m.ReleaseTag != rel.TagName {
		return ReleaseManifest{}, false, errors.New("manifest tag or schema mismatch")
	}
	if NormalizeVersion(m.Version) != NormalizeVersion(rel.TagName) {
		return ReleaseManifest{}, false, errors.New("manifest version mismatch")
	}
	srv := m.Images.Server
	if srv.Image == "" || !digestRe.MatchString(srv.Digest) {
		return ReleaseManifest{}, false, errors.New("manifest server image digest invalid")
	}
	if srv.Reference != srv.Image+"@"+srv.Digest {
		return ReleaseManifest{}, false, errors.New("manifest server image reference mismatch")
	}
	return m, true, nil
}

func (s *Service) downloadLimited(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mergerail/"+s.opts.Build.Version)
	if tok := strings.TrimSpace(s.opts.GitHubToken); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := s.opts.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s returned HTTP %d", rawURL, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

func parseChecksumLine(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	return strings.ToLower(fields[0])
}

func sanitizeFilename(v string) string {
	var b strings.Builder
	for _, r := range v {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func pruneBackups(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type fileEntry struct {
		name string
		mod  time.Time
	}
	var files []fileEntry
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileEntry{name: e.Name(), mod: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for i := keep; i < len(files); i++ {
		_ = os.Remove(filepath.Join(dir, files[i].name))
	}
}

func newOpID() (string, error) {
	return diagnosticid.New()
}
