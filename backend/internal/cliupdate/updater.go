package cliupdate

import (
	"context"
	"crypto/subtle"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/updater"
)

// DefaultRepo and safety limits governing GitHub release discovery and artifact verification.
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
	targetSV, okTarget := updater.ParseSemVer(targetTag)
	if !okTarget {
		return Result{}, fmt.Errorf("upstream release tag %q is not a valid SemVer", targetTag)
	}

	res := Result{
		CurrentVersion: opts.CurrentVersion,
		LatestVersion:  updater.NormalizeVersion(targetTag),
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
	res.UpdateAvailable = !okCur || updater.Compare(targetSV, curSV) > 0

	// Determine expected asset name early so check output and errors are informative.
	assetName, expectedBinary := expectedCLIArtifact(targetTag, opts.GOOS, opts.GOARCH)
	res.AssetName = assetName

	if handled := applyCheckOrSkipOutcome(&res, opts, okCur, targetTag); handled {
		return res, nil
	}

	if err := installVerifiedRelease(ctx, client, opts, rel, resolvedExe, assetName, expectedBinary, &res); err != nil {
		return res, err
	}

	res.Updated = true
	res.Action = ActionUpdated
	res.Message = fmt.Sprintf("Updated mergerail %s -> %s (%s)", opts.CurrentVersion, targetTag, resolvedExe)
	return res, nil
}

func applyCheckOrSkipOutcome(res *Result, opts Options, okCur bool, targetTag string) bool {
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
		return true
	}
	if opts.TargetVersion != "" || opts.Force {
		return false
	}
	if !okCur {
		res.Action = ActionDevBuildSkipped
		res.Message = fmt.Sprintf("Local development build (%s) not overwritten; run `mergerail update --force` or `mergerail update --version %s` to install %s", opts.CurrentVersion, targetTag, targetTag)
		return true
	}
	if !res.UpdateAvailable {
		res.Action = ActionUpToDate
		res.Message = fmt.Sprintf("Already up to date (%s)", opts.CurrentVersion)
		return true
	}
	return false
}

func installVerifiedRelease(
	ctx context.Context,
	client *http.Client,
	opts Options,
	rel githubRelease,
	resolvedExe, assetName, expectedBinary string,
	res *Result,
) error {
	if pkgMgr := detectPackageManager(resolvedExe); pkgMgr != "" && !opts.Force {
		return fmt.Errorf("mergerail appears to be managed by %s (%s); upgrade via that package manager or pass --force to replace it", pkgMgr, resolvedExe)
	}

	assetURL, checksumsURL, err := resolveRequiredReleaseAssets(rel, res.LatestTag, opts.GOOS, opts.GOARCH, assetName)
	if err != nil {
		return err
	}

	// Fail fast on write permissions before downloading the multi-MB archive.
	targetDir := filepath.Dir(resolvedExe)
	if err := probeDirWritable(targetDir); err != nil {
		return fmt.Errorf("cannot write to %s: %w (retry with elevated permissions or reinstall into ~/.local/bin/mergerail)", targetDir, err)
	}

	expectedSHA, err := fetchExpectedAssetSHA(ctx, client, opts, checksumsURL, assetName)
	if err != nil {
		return err
	}
	res.AssetSHA256 = expectedSHA

	statusf(opts.StatusWriter, "Downloading %s...\n", assetName)
	archiveFile, actualSHA, err := downloadAndHashArchive(ctx, client, opts, assetURL)
	if err != nil {
		return fmt.Errorf("download %s: %w", assetName, err)
	}
	defer func() { _ = os.Remove(archiveFile) }()

	statusf(opts.StatusWriter, "Verifying SHA-256 checksum...\n")
	if subtle.ConstantTimeCompare([]byte(actualSHA), []byte(expectedSHA)) != 1 {
		return fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", assetName, expectedSHA, actualSHA)
	}

	mode := targetFileMode(resolvedExe)
	stagedPath, err := extractVerifiedBinary(archiveFile, assetName, expectedBinary, targetDir, mode)
	if err != nil {
		return fmt.Errorf("extract %s: %w", assetName, err)
	}
	stagedCleaned := false
	defer func() {
		if !stagedCleaned {
			_ = os.Remove(stagedPath)
		}
	}()

	statusf(opts.StatusWriter, "Running pre-swap binary verification...\n")
	verifyFn := opts.VerifyBinary
	if verifyFn == nil {
		verifyFn = verifyExtractedBinary
	}
	if err := verifyFn(ctx, stagedPath); err != nil {
		return fmt.Errorf("downloaded binary failed self-check (original binary untouched): %w", err)
	}
	if err := replaceExecutable(stagedPath, resolvedExe, mode); err != nil {
		return fmt.Errorf("replace executable %s: %w", resolvedExe, err)
	}
	stagedCleaned = true
	return nil
}

func resolveRequiredReleaseAssets(rel githubRelease, targetTag, goos, goarch, assetName string) (string, string, error) {
	assetURL, checksumsURL, availCLI := findReleaseAssets(rel, assetName)
	if assetURL == "" {
		if len(availCLI) > 0 {
			return "", "", fmt.Errorf("release %s does not include a prebuilt CLI asset for %s/%s (expected %s; available: %s). Build from source with `just build-cli`",
				targetTag, goos, goarch, assetName, strings.Join(availCLI, ", "))
		}
		return "", "", fmt.Errorf("release %s does not include a prebuilt CLI asset for %s/%s (expected %s). Build from source with `just build-cli`",
			targetTag, goos, goarch, assetName)
	}
	if checksumsURL == "" {
		return "", "", fmt.Errorf("release %s is missing mandatory %s checksum file; refusing unverified update", targetTag, checksumsAssetName)
	}
	return assetURL, checksumsURL, nil
}

func fetchExpectedAssetSHA(ctx context.Context, client *http.Client, opts Options, checksumsURL, assetName string) (string, error) {
	statusf(opts.StatusWriter, "Fetching %s...\n", checksumsAssetName)
	checksumsRaw, err := downloadBytesLimited(ctx, client, opts, checksumsURL, maxChecksumsBytes)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", checksumsAssetName, err)
	}
	expectedSHA, ok := lookupChecksum(string(checksumsRaw), assetName)
	if !ok {
		return "", fmt.Errorf("%s does not contain a SHA-256 entry for %s", checksumsAssetName, assetName)
	}
	return expectedSHA, nil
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
