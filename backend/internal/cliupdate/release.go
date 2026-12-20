package cliupdate

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/updater"
)

type githubRelease struct {
	TagName     string        `json:"tag_name"`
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

func buildHTTPClient(opts Options) *http.Client {
	base := opts.HTTPClient
	if base == nil {
		base = &http.Client{Timeout: 60 * time.Second}
	}
	cloned := *base
	origCheck := base.CheckRedirect
	cloned.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if len(via) > 0 {
			prev := via[len(via)-1]
			if !opts.AllowInsecureHTTP && strings.EqualFold(prev.URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("refusing insecure redirect from %s to %s", prev.URL.Scheme, req.URL.Scheme)
			}
			if !strings.EqualFold(prev.URL.Host, req.URL.Host) {
				req.Header.Del("Authorization")
			}
		}
		if origCheck != nil {
			return origCheck(req, via)
		}
		return nil
	}
	return &cloned
}

func validateDownloadURL(raw string, allowInsecure bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("malformed URL %q: %w", raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "https" {
		return nil
	}
	if allowInsecure && scheme == "http" {
		return nil
	}
	return fmt.Errorf("refusing non-HTTPS URL %q", raw)
}

func fetchTargetRelease(ctx context.Context, client *http.Client, opts Options) (githubRelease, error) {
	if target := strings.TrimSpace(opts.TargetVersion); target != "" {
		sv, ok := updater.ParseSemVer(target)
		if !ok {
			return githubRelease{}, fmt.Errorf("invalid target version %q (expected SemVer such as v0.10.0)", target)
		}
		tag := "v" + sv.String()
		endpoint := fmt.Sprintf("%s/repos/%s/releases/tags/%s", opts.GitHubAPIBase, opts.Repo, url.PathEscape(tag))
		raw, err := downloadBytesLimited(ctx, client, opts, endpoint, maxReleasesResponseBytes)
		if err != nil {
			return githubRelease{}, fmt.Errorf("fetch release %s from %s: %w", tag, opts.Repo, err)
		}
		var rel githubRelease
		if err := json.Unmarshal(raw, &rel); err != nil {
			return githubRelease{}, fmt.Errorf("decode GitHub release %s: %w", tag, err)
		}
		if rel.Draft {
			return githubRelease{}, fmt.Errorf("release %s is a draft and cannot be installed", tag)
		}
		return rel, nil
	}

	endpoint := fmt.Sprintf("%s/repos/%s/releases?per_page=20", opts.GitHubAPIBase, opts.Repo)
	raw, err := downloadBytesLimited(ctx, client, opts, endpoint, maxReleasesResponseBytes)
	if err != nil {
		return githubRelease{}, fmt.Errorf("fetch releases from %s: %w", opts.Repo, err)
	}
	var releases []githubRelease
	if err := json.Unmarshal(raw, &releases); err != nil {
		return githubRelease{}, fmt.Errorf("decode GitHub releases: %w", err)
	}
	best, ok := selectBestRelease(releases, opts.Channel)
	if !ok {
		return githubRelease{}, fmt.Errorf("no %s release found in %s", opts.Channel, opts.Repo)
	}
	return best, nil
}

func selectBestRelease(releases []githubRelease, channel string) (githubRelease, bool) {
	var best githubRelease
	var bestVer updater.SemVer
	found := false
	for _, r := range releases {
		if r.Draft {
			continue
		}
		if channel == "stable" && r.Prerelease {
			continue
		}
		sv, ok := updater.ParseSemVer(r.TagName)
		if !ok {
			continue
		}
		if channel == "stable" && sv.Prerelease != "" {
			continue
		}
		if !found || updater.Compare(sv, bestVer) > 0 {
			best = r
			bestVer = sv
			found = true
		}
	}
	return best, found
}

func expectedCLIArtifact(tag, goos, goarch string) (assetName, binaryName string) {
	if goos == "windows" {
		return fmt.Sprintf("mergerail_%s_%s_%s.zip", tag, goos, goarch), "mergerail.exe"
	}
	return fmt.Sprintf("mergerail_%s_%s_%s.tar.gz", tag, goos, goarch), "mergerail"
}

func findReleaseAssets(rel githubRelease, targetAsset string) (assetURL, checksumsURL string, availableCLI []string) {
	for _, a := range rel.Assets {
		switch a.Name {
		case targetAsset:
			assetURL = a.BrowserDownloadURL
		case checksumsAssetName:
			checksumsURL = a.BrowserDownloadURL
		}
		if strings.HasPrefix(a.Name, "mergerail_") && (strings.HasSuffix(a.Name, ".tar.gz") || strings.HasSuffix(a.Name, ".zip")) {
			availableCLI = append(availableCLI, a.Name)
		}
	}
	sort.Strings(availableCLI)
	return assetURL, checksumsURL, availableCLI
}

func verifyOptionalManifest(ctx context.Context, client *http.Client, opts Options, rel githubRelease) (bool, error) {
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
		return false, nil
	}
	manifestRaw, err := downloadBytesLimited(ctx, client, opts, manifestURL, maxManifestBytes)
	if err != nil {
		return false, err
	}
	shaRaw, err := downloadBytesLimited(ctx, client, opts, shaURL, maxManifestShaBytes)
	if err != nil {
		return false, err
	}
	expected := firstChecksumToken(string(shaRaw))
	if !isHexSHA256(expected) {
		return false, errors.New("invalid release-manifest.json.sha256 format")
	}
	sum := sha256.Sum256(manifestRaw)
	actual := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
		return false, errors.New("release-manifest.json SHA-256 mismatch")
	}
	var m updater.ReleaseManifest
	if err := json.Unmarshal(manifestRaw, &m); err != nil {
		return false, fmt.Errorf("parse release-manifest.json: %w", err)
	}
	if m.SchemaVersion != 1 || m.ReleaseTag != rel.TagName {
		return false, fmt.Errorf("release-manifest.json tag/schema mismatch (got schema=%d tag=%q, want tag=%q)", m.SchemaVersion, m.ReleaseTag, rel.TagName)
	}
	if updater.NormalizeVersion(m.Version) != updater.NormalizeVersion(rel.TagName) {
		return false, fmt.Errorf("release-manifest.json version mismatch (got %q, want %q)", m.Version, rel.TagName)
	}
	return true, nil
}

func downloadBytesLimited(ctx context.Context, client *http.Client, opts Options, rawURL string, maxBytes int64) ([]byte, error) {
	if err := validateDownloadURL(rawURL, opts.AllowInsecureHTTP); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mergerail/"+opts.CurrentVersion)
	if strings.HasPrefix(rawURL, opts.GitHubAPIBase) {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	if tok := strings.TrimSpace(opts.GitHubToken); tok != "" && isSameOriginHost(rawURL, opts.GitHubAPIBase) {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response from %s exceeds %d byte safety limit", rawURL, maxBytes)
	}
	return data, nil
}

func downloadAndHashArchive(ctx context.Context, client *http.Client, opts Options, rawURL string) (tempPath, shaHex string, err error) {
	if err := validateDownloadURL(rawURL, opts.AllowInsecureHTTP); err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "mergerail/"+opts.CurrentVersion)
	if tok := strings.TrimSpace(opts.GitHubToken); tok != "" && isSameOriginHost(rawURL, opts.GitHubAPIBase) {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("HTTP %d from %s", resp.StatusCode, rawURL)
	}

	tmp, err := os.CreateTemp("", "mergerail-archive-*")
	if err != nil {
		return "", "", err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, maxArchiveBytes+1))
	if err != nil {
		cleanup()
		return "", "", err
	}
	if n > maxArchiveBytes {
		cleanup()
		return "", "", fmt.Errorf("archive exceeds %d byte safety limit", maxArchiveBytes)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", "", err
	}
	return tmpPath, hex.EncodeToString(h.Sum(nil)), nil
}

func lookupChecksum(raw, assetName string) (string, bool) {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		if !isHexSHA256(sum) {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = strings.TrimPrefix(name, "./")
		if name == assetName {
			return sum, true
		}
	}
	return "", false
}

func firstChecksumToken(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	return strings.ToLower(fields[0])
}

func isHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func isSameOriginHost(rawURL, apiBase string) bool {
	u1, err1 := url.Parse(rawURL)
	u2, err2 := url.Parse(apiBase)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(u1.Host, u2.Host)
}
