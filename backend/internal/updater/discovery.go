package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/diagnosticid"
)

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
