package cliupdate

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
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
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/updater"
)

const (
	DefaultRepo              = "GeWuYou/mergerail"
	defaultGitHubAPIBase     = "https://api.github.com"
	maxReleasesResponseBytes = 4 << 20
	maxChecksumsBytes        = 64 << 10
	maxManifestBytes         = 1 << 20
	maxManifestShaBytes      = 4 << 10
	maxArchiveBytes          = 64 << 20
	maxBinaryBytes           = 64 << 20
	checksumsAssetName       = "SHA256SUMS.txt"
	manifestAssetName        = "release-manifest.json"
	manifestShaAssetName     = "release-manifest.json.sha256"
	smokeTestTimeout         = 5 * time.Second
)

// Action describes the outcome of a CLI update check or execution.
const (
	ActionUpToDate        = "up_to_date"
	ActionCheckOnly       = "check_only"
	ActionDevBuildSkipped = "dev_build_skipped"
	ActionUpdated         = "updated"
)

// Options configures a CLI self-update run.
type Options struct {
	CurrentVersion    string
	Repo              string
	Channel           string // "stable" (default) | "beta"
	TargetVersion     string // optional explicit tag/version to install or roll back to
	Force             bool
	CheckOnly         bool
	GitHubToken       string
	GitHubAPIBase     string
	AllowInsecureHTTP bool // test-only seam; never enabled in production CLI
	GOOS              string
	GOARCH            string
	ExecutablePath    string
	HTTPClient        *http.Client
	StatusWriter      io.Writer
	VerifyBinary      func(ctx context.Context, stagedPath string) error
}

// Result captures the structured outcome of Run.
type Result struct {
	CurrentVersion   string `json:"current_version"`
	LatestVersion    string `json:"latest_version"`
	LatestTag        string `json:"latest_tag"`
	ReleaseURL       string `json:"release_url,omitempty"`
	AssetName        string `json:"asset_name,omitempty"`
	AssetSHA256      string `json:"asset_sha256,omitempty"`
	ManifestVerified bool   `json:"manifest_verified"`
	ExecutablePath   string `json:"executable_path,omitempty"`
	UpdateAvailable  bool   `json:"update_available"`
	Updated          bool   `json:"updated"`
	Action           string `json:"action"`
	Message          string `json:"message"`
}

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

// Run checks for a newer MergeRail CLI release and optionally performs a verified atomic self-update.
func Run(ctx context.Context, opts Options) (Result, error) {
	opts = normalizeOptions(opts)
	client := buildHTTPClient(opts)

	resolvedExe, exeErr := resolveExecutablePath(opts.ExecutablePath)
	if exeErr != nil && !opts.CheckOnly {
		return Result{}, fmt.Errorf("resolve current executable path: %w", exeErr)
	}

	statusf(opts.StatusWriter, "Checking %s (%s channel) for updates...\n", opts.Repo, opts.Channel)
	rel, err := fetchTargetRelease(ctx, client, opts)
	if err != nil {
		return Result{}, err
	}

	targetTag := strings.TrimSpace(rel.TagName)
	targetVer := updater.NormalizeVersion(targetTag)
	targetSV, okTarget := updater.ParseSemVer(targetTag)
	if !okTarget {
		return Result{}, fmt.Errorf("upstream release tag %q is not a valid SemVer", targetTag)
	}

	res := Result{
		CurrentVersion: opts.CurrentVersion,
		LatestVersion:  targetVer,
		LatestTag:      targetTag,
		ReleaseURL:     rel.HTMLURL,
		ExecutablePath: resolvedExe,
	}

	// Verify release manifest when attached (defense in depth; fail closed on tampering).
	manifestVerified, err := verifyOptionalManifest(ctx, client, opts, rel)
	if err != nil {
		return res, fmt.Errorf("verify release manifest for %s: %w", targetTag, err)
	}
	res.ManifestVerified = manifestVerified

	curSV, okCur := updater.ParseSemVer(opts.CurrentVersion)
	if okCur {
		res.UpdateAvailable = updater.Compare(targetSV, curSV) > 0
	} else {
		res.UpdateAvailable = true
	}

	// Determine expected asset name early so check output and errors are informative.
	assetName, expectedBinary := expectedCLIArtifact(targetTag, opts.GOOS, opts.GOARCH)
	res.AssetName = assetName

	if opts.CheckOnly {
		res.Action = ActionCheckOnly
		switch {
		case !okCur:
			res.Message = fmt.Sprintf("Local build %s; latest %s release is %s (run `mergerail update --force` to install)", opts.CurrentVersion, opts.Channel, targetTag)
		case res.UpdateAvailable:
			res.Message = fmt.Sprintf("Update available: %s -> %s (run `mergerail update` to upgrade)", opts.CurrentVersion, targetTag)
		default:
			res.Message = fmt.Sprintf("Already up to date (%s)", opts.CurrentVersion)
		}
		return res, nil
	}

	if opts.TargetVersion == "" {
		if !okCur && !opts.Force {
			res.Action = ActionDevBuildSkipped
			res.Message = fmt.Sprintf("Local development build (%s) not overwritten; run `mergerail update --force` or `mergerail update --version %s` to install %s", opts.CurrentVersion, targetTag, targetTag)
			return res, nil
		}
		if okCur && !res.UpdateAvailable && !opts.Force {
			res.Action = ActionUpToDate
			res.Message = fmt.Sprintf("Already up to date (%s)", opts.CurrentVersion)
			return res, nil
		}
	}

	if pkgMgr := detectPackageManager(resolvedExe); pkgMgr != "" && !opts.Force {
		return res, fmt.Errorf("mergerail appears to be managed by %s (%s); upgrade via that package manager or pass --force to replace it", pkgMgr, resolvedExe)
	}

	assetURL, checksumsURL, availCLI := findReleaseAssets(rel, assetName)
	if assetURL == "" {
		if len(availCLI) > 0 {
			return res, fmt.Errorf("release %s does not include a prebuilt CLI asset for %s/%s (expected %s; available: %s). Build from source with `just build-cli`",
				targetTag, opts.GOOS, opts.GOARCH, assetName, strings.Join(availCLI, ", "))
		}
		return res, fmt.Errorf("release %s does not include a prebuilt CLI asset for %s/%s (expected %s). Build from source with `just build-cli`",
			targetTag, opts.GOOS, opts.GOARCH, assetName)
	}
	if checksumsURL == "" {
		return res, fmt.Errorf("release %s is missing mandatory %s checksum file; refusing unverified update", targetTag, checksumsAssetName)
	}

	// Fail fast on write permissions before downloading the multi-MB archive.
	targetDir := filepath.Dir(resolvedExe)
	if err := probeDirWritable(targetDir); err != nil {
		return res, fmt.Errorf("cannot write to %s: %w (retry with elevated permissions or reinstall into ~/.local/bin/mergerail)", targetDir, err)
	}

	statusf(opts.StatusWriter, "Fetching %s...\n", checksumsAssetName)
	checksumsRaw, err := downloadBytesLimited(ctx, client, opts, checksumsURL, maxChecksumsBytes)
	if err != nil {
		return res, fmt.Errorf("download %s: %w", checksumsAssetName, err)
	}
	expectedSHA, ok := lookupChecksum(string(checksumsRaw), assetName)
	if !ok {
		return res, fmt.Errorf("%s does not contain a SHA-256 entry for %s", checksumsAssetName, assetName)
	}
	res.AssetSHA256 = expectedSHA

	statusf(opts.StatusWriter, "Downloading %s...\n", assetName)
	archiveFile, actualSHA, err := downloadAndHashArchive(ctx, client, opts, assetURL)
	if err != nil {
		return res, fmt.Errorf("download %s: %w", assetName, err)
	}
	defer func() { _ = os.Remove(archiveFile) }()

	statusf(opts.StatusWriter, "Verifying SHA-256 checksum...\n")
	if subtle.ConstantTimeCompare([]byte(actualSHA), []byte(expectedSHA)) != 1 {
		return res, fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", assetName, expectedSHA, actualSHA)
	}

	mode := targetFileMode(resolvedExe)
	stagedPath, err := extractVerifiedBinary(archiveFile, assetName, expectedBinary, targetDir, mode)
	if err != nil {
		return res, fmt.Errorf("extract %s: %w", assetName, err)
	}
	stagedCleaned := false
	cleanupStaged := func() {
		if !stagedCleaned {
			_ = os.Remove(stagedPath)
			stagedCleaned = true
		}
	}
	defer cleanupStaged()

	statusf(opts.StatusWriter, "Running pre-swap binary verification...\n")
	verifyFn := opts.VerifyBinary
	if verifyFn == nil {
		verifyFn = verifyExtractedBinary
	}
	if err := verifyFn(ctx, stagedPath); err != nil {
		return res, fmt.Errorf("downloaded binary failed self-check (original binary untouched): %w", err)
	}

	if err := replaceExecutable(stagedPath, resolvedExe, mode); err != nil {
		return res, fmt.Errorf("replace executable %s: %w", resolvedExe, err)
	}
	stagedCleaned = true

	res.Updated = true
	res.Action = ActionUpdated
	res.Message = fmt.Sprintf("Updated mergerail %s -> %s (%s)", opts.CurrentVersion, targetTag, resolvedExe)
	return res, nil
}

func normalizeOptions(opts Options) Options {
	if strings.TrimSpace(opts.Repo) == "" {
		opts.Repo = DefaultRepo
	}
	opts.Repo = strings.Trim(strings.TrimSpace(opts.Repo), "/")
	if strings.EqualFold(strings.TrimSpace(opts.Channel), "beta") || strings.EqualFold(strings.TrimSpace(opts.Channel), "prerelease") {
		opts.Channel = "beta"
	} else {
		opts.Channel = "stable"
	}
	if strings.TrimSpace(opts.GitHubAPIBase) == "" {
		opts.GitHubAPIBase = defaultGitHubAPIBase
	}
	opts.GitHubAPIBase = strings.TrimRight(strings.TrimSpace(opts.GitHubAPIBase), "/")
	if strings.TrimSpace(opts.GitHubToken) == "" {
		opts.GitHubToken = firstNonEmpty(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN"))
	}
	if strings.TrimSpace(opts.GOOS) == "" {
		opts.GOOS = runtime.GOOS
	}
	if strings.TrimSpace(opts.GOARCH) == "" {
		opts.GOARCH = runtime.GOARCH
	}
	if strings.TrimSpace(opts.CurrentVersion) == "" {
		opts.CurrentVersion = "dev"
	}
	return opts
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

func extractVerifiedBinary(archivePath, assetName, expectedBinary, targetDir string, mode os.FileMode) (string, error) {
	if strings.HasSuffix(assetName, ".zip") {
		return extractFromZip(archivePath, expectedBinary, targetDir, mode)
	}
	return extractFromTarGz(archivePath, expectedBinary, targetDir, mode)
}

func extractFromTarGz(archivePath, expectedBinary, targetDir string, mode os.FileMode) (string, error) {
	f, err := os.Open(archivePath) //nolint:gosec // G304: opens verified temporary release archive downloaded by updater
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("open gzip stream: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	var stagedPath string
	found := false

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if stagedPath != "" {
				_ = os.Remove(stagedPath)
			}
			return "", fmt.Errorf("read tar entry: %w", err)
		}
		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeGNULongName {
			continue
		}
		cleanName, ok := validateSingleArchiveEntry(hdr.Name, expectedBinary)
		if !ok {
			if stagedPath != "" {
				_ = os.Remove(stagedPath)
			}
			return "", fmt.Errorf("unexpected or unsafe tar entry %q", hdr.Name)
		}
		if hdr.Typeflag != tar.TypeReg {
			if stagedPath != "" {
				_ = os.Remove(stagedPath)
			}
			return "", fmt.Errorf("refusing non-regular tar entry %q (type=%v)", cleanName, hdr.Typeflag)
		}
		if found {
			if stagedPath != "" {
				_ = os.Remove(stagedPath)
			}
			return "", fmt.Errorf("archive contains duplicate %q entry", expectedBinary)
		}
		if hdr.Size < 0 || hdr.Size > maxBinaryBytes {
			return "", fmt.Errorf("binary entry %q size %d exceeds limit", cleanName, hdr.Size)
		}
		stagedPath, err = writeStagedBinary(targetDir, tr, mode)
		if err != nil {
			return "", err
		}
		found = true
	}

	if !found {
		return "", fmt.Errorf("archive did not contain expected binary %q", expectedBinary)
	}
	return stagedPath, nil
}

func extractFromZip(archivePath, expectedBinary, targetDir string, mode os.FileMode) (string, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", fmt.Errorf("open zip archive: %w", err)
	}
	defer func() { _ = zr.Close() }()

	var stagedPath string
	found := false
	for _, zf := range zr.File {
		cleanName, ok := validateSingleArchiveEntry(zf.Name, expectedBinary)
		if !ok {
			if stagedPath != "" {
				_ = os.Remove(stagedPath)
			}
			return "", fmt.Errorf("unexpected or unsafe zip entry %q", zf.Name)
		}
		if !zf.Mode().IsRegular() {
			if stagedPath != "" {
				_ = os.Remove(stagedPath)
			}
			return "", fmt.Errorf("refusing non-regular zip entry %q", cleanName)
		}
		if found {
			if stagedPath != "" {
				_ = os.Remove(stagedPath)
			}
			return "", fmt.Errorf("archive contains duplicate %q entry", expectedBinary)
		}
		if zf.UncompressedSize64 > maxBinaryBytes {
			return "", fmt.Errorf("binary entry %q size %d exceeds limit", cleanName, zf.UncompressedSize64)
		}
		rc, err := zf.Open()
		if err != nil {
			return "", err
		}
		stagedPath, err = writeStagedBinary(targetDir, rc, mode)
		closeErr := rc.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			_ = os.Remove(stagedPath)
			return "", closeErr
		}
		found = true
	}
	if !found {
		return "", fmt.Errorf("zip archive did not contain expected binary %q", expectedBinary)
	}
	return stagedPath, nil
}

func validateSingleArchiveEntry(rawName, expectedBinary string) (string, bool) {
	normalized := strings.ReplaceAll(rawName, "\\", "/")
	if strings.HasPrefix(normalized, "/") || strings.Contains(normalized, "..") {
		return "", false
	}
	cleaned := path.Clean(strings.TrimPrefix(normalized, "./"))
	if cleaned != expectedBinary {
		return "", false
	}
	return cleaned, true
}

func writeStagedBinary(targetDir string, r io.Reader, mode os.FileMode) (string, error) {
	tmp, err := os.CreateTemp(targetDir, ".mergerail-update-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	n, err := io.Copy(tmp, io.LimitReader(r, maxBinaryBytes+1))
	if err != nil {
		cleanup()
		return "", err
	}
	if n == 0 {
		cleanup()
		return "", errors.New("extracted binary is empty")
	}
	if n > maxBinaryBytes {
		cleanup()
		return "", fmt.Errorf("extracted binary exceeds %d byte safety limit", maxBinaryBytes)
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

func verifyExtractedBinary(ctx context.Context, stagedPath string) error {
	verifyCtx, cancel := context.WithTimeout(ctx, smokeTestTimeout)
	defer cancel()
	out, err := exec.CommandContext(verifyCtx, stagedPath, "version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("execute %s version: %w (output: %s)", filepath.Base(stagedPath), err, strings.TrimSpace(string(out)))
	}
	trimmed := strings.TrimSpace(string(out))
	if !strings.HasPrefix(trimmed, "mergerail ") {
		return fmt.Errorf("unexpected version output %q", trimmed)
	}
	return nil
}

func resolveExecutablePath(explicit string) (string, error) {
	p := strings.TrimSpace(explicit)
	if p == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		p = exe
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved, nil
	}
	return filepath.Clean(p), nil
}

func targetFileMode(targetPath string) os.FileMode {
	if info, err := os.Stat(targetPath); err == nil {
		perm := info.Mode().Perm() | 0o111
		if perm != 0 {
			return perm
		}
	}
	return 0o755
}

func probeDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".mergerail-writecheck-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

func detectPackageManager(resolvedPath string) string {
	slash := filepath.ToSlash(strings.ToLower(resolvedPath))
	switch {
	case strings.Contains(slash, "/cellar/") || strings.Contains(slash, "/homebrew/"):
		return "Homebrew (`brew upgrade mergerail`)"
	case strings.Contains(slash, "/.bun/install/"):
		return "Bun (`bun update -g mergerail`)"
	case strings.Contains(slash, "/node_modules/"):
		return "npm (`npm update -g mergerail`)"
	default:
		return ""
	}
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

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func statusf(w io.Writer, format string, args ...any) {
	if w == nil {
		return
	}
	_, _ = fmt.Fprintf(w, format, args...)
}
