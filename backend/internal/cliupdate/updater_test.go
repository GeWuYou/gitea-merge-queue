package cliupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type mockReleaseFixture struct {
	tag              string
	prerelease       bool
	assetName        string
	archiveBytes     []byte
	checksumsContent string
	manifestBytes    []byte
	manifestSha      string
	omitChecksums    bool
	omitManifest     bool
}

func makeTarGz(t *testing.T, entries []struct {
	name     string
	body     []byte
	typeflag byte
	linkname string
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o755,
			Size:     int64(len(e.body)),
			Typeflag: tf,
			Linkname: e.linkname,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar WriteHeader: %v", err)
		}
		if tf == tar.TypeReg {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("tar Write: %v", err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

func makeZip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip Create: %v", err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatalf("zip Write: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip Close: %v", err)
	}
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func makeShellBinary(versionStr string) []byte {
	return []byte(fmt.Sprintf("#!/bin/sh\necho \"mergerail %s (commit=abc1234, built=2026-12-19T00:00:00Z)\"\n", versionStr))
}

func buildMockReleaseJSON(baseURL string, f mockReleaseFixture) githubRelease {
	assets := []githubAsset{}
	if f.assetName != "" {
		assets = append(assets, githubAsset{
			Name:               f.assetName,
			BrowserDownloadURL: baseURL + "/download/" + f.tag + "/" + f.assetName,
		})
	}
	if !f.omitChecksums {
		assets = append(assets, githubAsset{
			Name:               checksumsAssetName,
			BrowserDownloadURL: baseURL + "/download/" + f.tag + "/" + checksumsAssetName,
		})
	}
	if !f.omitManifest && len(f.manifestBytes) > 0 {
		assets = append(assets,
			githubAsset{Name: manifestAssetName, BrowserDownloadURL: baseURL + "/download/" + f.tag + "/" + manifestAssetName},
			githubAsset{Name: manifestShaAssetName, BrowserDownloadURL: baseURL + "/download/" + f.tag + "/" + manifestShaAssetName},
		)
	}
	return githubRelease{
		TagName:     f.tag,
		HTMLURL:     "https://github.com/GeWuYou/mergerail/releases/tag/" + f.tag,
		Prerelease:  f.prerelease,
		PublishedAt: time.Now().UTC(),
		Assets:      assets,
	}
}

func serveMockDownload(w http.ResponseWriter, r *http.Request, byTag map[string]mockReleaseFixture, archiveDownloads *atomic.Int32) {
	rest := strings.TrimPrefix(r.URL.Path, "/download/")
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	f, ok := byTag[parts[0]]
	if !ok {
		http.NotFound(w, r)
		return
	}
	switch parts[1] {
	case checksumsAssetName:
		_, _ = w.Write([]byte(f.checksumsContent))
	case manifestAssetName:
		_, _ = w.Write(f.manifestBytes)
	case manifestShaAssetName:
		_, _ = w.Write([]byte(f.manifestSha + "  release-manifest.json\n"))
	case f.assetName:
		if archiveDownloads != nil {
			archiveDownloads.Add(1)
		}
		_, _ = w.Write(f.archiveBytes)
	default:
		http.NotFound(w, r)
	}
}

func newMockReleaseServer(t *testing.T, fixtures []mockReleaseFixture, archiveDownloads *atomic.Int32) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	byTag := make(map[string]mockReleaseFixture, len(fixtures))
	for _, f := range fixtures {
		byTag[f.tag] = f
	}

	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/GeWuYou/mergerail/releases":
			out := make([]githubRelease, 0, len(fixtures))
			for _, f := range fixtures {
				out = append(out, buildMockReleaseJSON(srv.URL, f))
			}
			_ = json.NewEncoder(w).Encode(out)
		case strings.HasPrefix(r.URL.Path, "/repos/GeWuYou/mergerail/releases/tags/"):
			tag := strings.TrimPrefix(r.URL.Path, "/repos/GeWuYou/mergerail/releases/tags/")
			f, ok := byTag[tag]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(buildMockReleaseJSON(srv.URL, f))
		case strings.HasPrefix(r.URL.Path, "/download/"):
			serveMockDownload(w, r, byTag, archiveDownloads)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func makeValidFixture(t *testing.T, tag, goos, goarch string, binaryBody []byte, prerelease bool) mockReleaseFixture {
	t.Helper()
	assetName, binName := expectedCLIArtifact(tag, goos, goarch)
	var archive []byte
	if strings.HasSuffix(assetName, ".zip") {
		archive = makeZip(t, map[string][]byte{binName: binaryBody})
	} else {
		archive = makeTarGz(t, []struct {
			name     string
			body     []byte
			typeflag byte
			linkname string
		}{{name: binName, body: binaryBody}})
	}
	manifest := map[string]any{
		"schema_version": 1,
		"version":        strings.TrimPrefix(tag, "v"),
		"release_tag":    tag,
		"channel":        "stable",
	}
	manifestRaw, _ := json.Marshal(manifest)
	return mockReleaseFixture{
		tag:              tag,
		prerelease:       prerelease,
		assetName:        assetName,
		archiveBytes:     archive,
		checksumsContent: fmt.Sprintf("%s  %s\n", sha256Hex(archive), assetName),
		manifestBytes:    manifestRaw,
		manifestSha:      sha256Hex(manifestRaw),
	}
}

func TestRunEndToEndTarGzUpgradeAndSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script smoke test requires Unix")
	}
	dir := t.TempDir()
	realExe := filepath.Join(dir, "mergerail-real")
	linkExe := filepath.Join(dir, "mergerail")
	if err := os.WriteFile(realExe, makeShellBinary("v0.9.0"), 0o755); err != nil {
		t.Fatalf("write initial binary: %v", err)
	}
	if err := os.Symlink(realExe, linkExe); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	newBin := makeShellBinary("v0.10.0")
	fix := makeValidFixture(t, "v0.10.0", runtime.GOOS, runtime.GOARCH, newBin, false)
	var dl atomic.Int32
	srv := newMockReleaseServer(t, []mockReleaseFixture{fix}, &dl)

	res, err := Run(context.Background(), Options{
		CurrentVersion:    "v0.9.0",
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		ExecutablePath:    linkExe,
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if !res.Updated || res.Action != ActionUpdated || !res.ManifestVerified || res.LatestTag != "v0.10.0" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.ExecutablePath != realExe {
		t.Fatalf("expected symlink to resolve to %s, got %s", realExe, res.ExecutablePath)
	}
	if dl.Load() != 1 {
		t.Fatalf("expected 1 archive download, got %d", dl.Load())
	}
	got, err := os.ReadFile(realExe)
	if err != nil {
		t.Fatalf("read updated binary: %v", err)
	}
	if !bytes.Equal(got, newBin) {
		t.Fatalf("binary content mismatch: got %q", string(got))
	}
	info, err := os.Stat(realExe)
	if err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected executable mode, got %v (err=%v)", info.Mode(), err)
	}
}

func TestRunZipExtractionForWindowsAsset(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "mergerail.exe")
	if err := os.WriteFile(exe, []byte("old-win-bin"), 0o755); err != nil {
		t.Fatalf("write initial exe: %v", err)
	}
	newBin := []byte("new-win-bin-v0.11.0")
	fix := makeValidFixture(t, "v0.11.0", "windows", "amd64", newBin, false)
	srv := newMockReleaseServer(t, []mockReleaseFixture{fix}, nil)

	res, err := Run(context.Background(), Options{
		CurrentVersion:    "v0.10.0",
		GOOS:              "windows",
		GOARCH:            "amd64",
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		ExecutablePath:    exe,
		VerifyBinary: func(_ context.Context, stagedPath string) error {
			b, err := os.ReadFile(stagedPath)
			if err != nil || !bytes.Equal(b, newBin) {
				return fmt.Errorf("unexpected staged windows binary")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Run zip failed: %v", err)
	}
	if !res.Updated || res.AssetName != "mergerail_v0.11.0_windows_amd64.zip" {
		t.Fatalf("unexpected zip result: %+v", res)
	}
	got, _ := os.ReadFile(exe)
	if !bytes.Equal(got, newBin) {
		t.Fatalf("expected replaced windows binary")
	}
}

func TestRunSemVerLocalBuildAndCheckAndChannels(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script smoke test requires Unix")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "mergerail")
	_ = os.WriteFile(exe, makeShellBinary("v0.10.0"), 0o755)

	f09 := makeValidFixture(t, "v0.9.0", runtime.GOOS, runtime.GOARCH, makeShellBinary("v0.9.0"), false)
	f10 := makeValidFixture(t, "v0.10.0", runtime.GOOS, runtime.GOARCH, makeShellBinary("v0.10.0"), false)
	f11Beta := makeValidFixture(t, "v0.11.0-beta.1", runtime.GOOS, runtime.GOARCH, makeShellBinary("v0.11.0-beta.1"), true)
	var dl atomic.Int32
	srv := newMockReleaseServer(t, []mockReleaseFixture{f09, f10, f11Beta}, &dl)

	// 1. v0.10.0+local.97840c1 vs v0.10.0 -> up_to_date, zero downloads.
	res, err := Run(context.Background(), Options{
		CurrentVersion:    "v0.10.0+local.97840c1",
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		ExecutablePath:    exe,
	})
	if err != nil || res.Action != ActionUpToDate || res.Updated || dl.Load() != 0 {
		t.Fatalf("expected up_to_date for +local build, got res=%+v err=%v dl=%d", res, err, dl.Load())
	}

	// 2. --check mode reports available update without downloading archive.
	res, err = Run(context.Background(), Options{
		CurrentVersion:    "v0.9.0",
		CheckOnly:         true,
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		ExecutablePath:    exe,
	})
	if err != nil || res.Action != ActionCheckOnly || !res.UpdateAvailable || res.Updated || dl.Load() != 0 {
		t.Fatalf("expected check_only with no downloads, got res=%+v err=%v dl=%d", res, err, dl.Load())
	}

	// 3. dev build skipped without --force.
	res, err = Run(context.Background(), Options{
		CurrentVersion:    "dev",
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		ExecutablePath:    exe,
	})
	if err != nil || res.Action != ActionDevBuildSkipped || res.Updated || dl.Load() != 0 {
		t.Fatalf("expected dev_build_skipped, got res=%+v err=%v dl=%d", res, err, dl.Load())
	}

	// 4. dev build replaced with --force.
	res, err = Run(context.Background(), Options{
		CurrentVersion:    "dev",
		Force:             true,
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		ExecutablePath:    exe,
	})
	if err != nil || !res.Updated || res.LatestTag != "v0.10.0" {
		t.Fatalf("expected forced dev update to v0.10.0, got res=%+v err=%v", res, err)
	}

	// 5. Explicit --version v0.9.0 rollback succeeds.
	res, err = Run(context.Background(), Options{
		CurrentVersion:    "v0.10.0",
		TargetVersion:     "0.9.0",
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		ExecutablePath:    exe,
	})
	if err != nil || !res.Updated || res.LatestTag != "v0.9.0" {
		t.Fatalf("expected rollback to v0.9.0, got res=%+v err=%v", res, err)
	}

	// 6. --channel beta selects prerelease v0.11.0-beta.1.
	res, err = Run(context.Background(), Options{
		CurrentVersion:    "v0.10.0+local.97840c1",
		Channel:           "beta",
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		ExecutablePath:    exe,
	})
	if err != nil || !res.Updated || res.LatestTag != "v0.11.0-beta.1" {
		t.Fatalf("expected beta upgrade to v0.11.0-beta.1, got res=%+v err=%v", res, err)
	}
}

func TestRunSecurityFailuresPreserveOriginalBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix security tests")
	}
	origBytes := makeShellBinary("v0.9.0")
	assetName, _ := expectedCLIArtifact("v0.10.0", runtime.GOOS, runtime.GOARCH)

	cases := []struct {
		name      string
		fixtureFn func() mockReleaseFixture
		wantErr   string
	}{
		{
			name: "sha256 mismatch",
			fixtureFn: func() mockReleaseFixture {
				f := makeValidFixture(t, "v0.10.0", runtime.GOOS, runtime.GOARCH, makeShellBinary("v0.10.0"), false)
				f.checksumsContent = strings.Repeat("a", 64) + "  " + assetName + "\n"
				return f
			},
			wantErr: "SHA-256 mismatch",
		},
		{
			name: "manifest sha256 mismatch",
			fixtureFn: func() mockReleaseFixture {
				f := makeValidFixture(t, "v0.10.0", runtime.GOOS, runtime.GOARCH, makeShellBinary("v0.10.0"), false)
				f.manifestSha = strings.Repeat("b", 64)
				return f
			},
			wantErr: "release-manifest.json SHA-256 mismatch",
		},
		{
			name: "tar path traversal",
			fixtureFn: func() mockReleaseFixture {
				badArchive := makeTarGz(t, []struct {
					name     string
					body     []byte
					typeflag byte
					linkname string
				}{{name: "../evil", body: makeShellBinary("v0.10.0")}})
				return mockReleaseFixture{
					tag:              "v0.10.0",
					assetName:        assetName,
					archiveBytes:     badArchive,
					checksumsContent: fmt.Sprintf("%s  %s\n", sha256Hex(badArchive), assetName),
					omitManifest:     true,
				}
			},
			wantErr: "unsafe tar entry",
		},
		{
			name: "tar symlink entry",
			fixtureFn: func() mockReleaseFixture {
				badArchive := makeTarGz(t, []struct {
					name     string
					body     []byte
					typeflag byte
					linkname string
				}{{name: "mergerail", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}})
				return mockReleaseFixture{
					tag:              "v0.10.0",
					assetName:        assetName,
					archiveBytes:     badArchive,
					checksumsContent: fmt.Sprintf("%s  %s\n", sha256Hex(badArchive), assetName),
					omitManifest:     true,
				}
			},
			wantErr: "non-regular tar entry",
		},
		{
			name: "broken binary fails smoke check",
			fixtureFn: func() mockReleaseFixture {
				return makeValidFixture(t, "v0.10.0", runtime.GOOS, runtime.GOARCH, []byte("#!/bin/sh\necho bad-output\nexit 1\n"), false)
			},
			wantErr: "failed self-check",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "mergerail")
			if err := os.WriteFile(exe, origBytes, 0o755); err != nil {
				t.Fatalf("write original: %v", err)
			}
			srv := newMockReleaseServer(t, []mockReleaseFixture{tc.fixtureFn()}, nil)
			_, err := Run(context.Background(), Options{
				CurrentVersion:    "v0.9.0",
				GitHubAPIBase:     srv.URL,
				AllowInsecureHTTP: true,
				ExecutablePath:    exe,
			})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
			after, _ := os.ReadFile(exe)
			if !bytes.Equal(after, origBytes) {
				t.Fatalf("original binary was mutated on failure")
			}
		})
	}
}

func TestRunPackageManagerGuardAndReadOnlyFailFast(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission test")
	}
	fix := makeValidFixture(t, "v0.10.0", runtime.GOOS, runtime.GOARCH, makeShellBinary("v0.10.0"), false)
	var dl atomic.Int32
	srv := newMockReleaseServer(t, []mockReleaseFixture{fix}, &dl)

	// Package manager guard triggers before downloading.
	brewDir := filepath.Join(t.TempDir(), "opt", "homebrew", "Cellar", "mergerail", "0.9.0", "bin")
	_ = os.MkdirAll(brewDir, 0o755)
	brewExe := filepath.Join(brewDir, "mergerail")
	_ = os.WriteFile(brewExe, makeShellBinary("v0.9.0"), 0o755)
	_, err := Run(context.Background(), Options{
		CurrentVersion:    "v0.9.0",
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		ExecutablePath:    brewExe,
	})
	if err == nil || !strings.Contains(err.Error(), "Homebrew") || dl.Load() != 0 {
		t.Fatalf("expected Homebrew guard without download, got err=%v dl=%d", err, dl.Load())
	}

	// Read-only dir fails fast before archive download (skip if running as root).
	if os.Geteuid() != 0 {
		roDir := filepath.Join(t.TempDir(), "ro")
		_ = os.MkdirAll(roDir, 0o755)
		roExe := filepath.Join(roDir, "mergerail")
		_ = os.WriteFile(roExe, makeShellBinary("v0.9.0"), 0o755)
		_ = os.Chmod(roDir, 0o555)
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })

		_, err = Run(context.Background(), Options{
			CurrentVersion:    "v0.9.0",
			GitHubAPIBase:     srv.URL,
			AllowInsecureHTTP: true,
			ExecutablePath:    roExe,
		})
		if err == nil || !strings.Contains(err.Error(), "cannot write to") || dl.Load() != 0 {
			t.Fatalf("expected fail-fast write error with 0 downloads, got err=%v dl=%d", err, dl.Load())
		}
	}
}

func TestNotifierCacheAndSkipRules(t *testing.T) {
	t.Setenv("MERGERAIL_NO_UPDATE_NOTIFIER", "")
	t.Setenv("CI", "")

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_ = json.NewEncoder(w).Encode([]githubRelease{
			{TagName: "v0.11.0", HTMLURL: "https://github.com/GeWuYou/mergerail/releases/tag/v0.11.0"},
		})
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "update-check.json")
	now := time.Now().UTC()

	// Pre-populate fresh cache -> returns notice with 0 HTTP hits.
	if err := writeNotifierCache(cachePath, updateCheckCache{
		CheckedAt:  now,
		LatestTag:  "v0.11.0",
		ReleaseURL: "https://github.com/GeWuYou/mergerail/releases/tag/v0.11.0",
	}); err != nil {
		t.Fatalf("write cache: %v", err)
	}
	h := StartBackgroundCheck(context.Background(), NotifierOptions{
		CurrentVersion:    "v0.10.0",
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		CachePath:         cachePath,
		IsTTY:             true,
		Now:               func() time.Time { return now.Add(time.Hour) },
	})
	notice := h.WaitNotice()
	if !strings.Contains(notice, "v0.10.0 -> v0.11.0") || hits.Load() != 0 {
		t.Fatalf("expected cached notice with 0 HTTP hits, got notice=%q hits=%d", notice, hits.Load())
	}

	// Non-TTY, dev build, CI, and opt-out env all return nil with 0 HTTP hits.
	if got := StartBackgroundCheck(context.Background(), NotifierOptions{CurrentVersion: "v0.10.0", CachePath: cachePath, IsTTY: false}); got != nil {
		t.Fatalf("expected nil handle for non-TTY")
	}
	if got := StartBackgroundCheck(context.Background(), NotifierOptions{CurrentVersion: "dev", CachePath: cachePath, IsTTY: true}); got != nil {
		t.Fatalf("expected nil handle for dev build")
	}

	t.Setenv("CI", "true")
	if got := StartBackgroundCheck(context.Background(), NotifierOptions{CurrentVersion: "v0.10.0", CachePath: cachePath, IsTTY: true}); got != nil {
		t.Fatalf("expected nil handle under CI")
	}
	t.Setenv("CI", "")
	t.Setenv("MERGERAIL_NO_UPDATE_NOTIFIER", "1")
	if got := StartBackgroundCheck(context.Background(), NotifierOptions{CurrentVersion: "v0.10.0", CachePath: cachePath, IsTTY: true}); got != nil {
		t.Fatalf("expected nil handle when opted out")
	}
	t.Setenv("MERGERAIL_NO_UPDATE_NOTIFIER", "")

	// Stale cache triggers background refresh and persists updated cache.
	stalePath := filepath.Join(t.TempDir(), "stale-cache.json")
	h2 := StartBackgroundCheck(context.Background(), NotifierOptions{
		CurrentVersion:    "v0.10.0",
		GitHubAPIBase:     srv.URL,
		AllowInsecureHTTP: true,
		CachePath:         stalePath,
		IsTTY:             true,
	})
	if h2 == nil {
		t.Fatalf("expected background notifier handle")
	}
	// Give the local loopback test server a brief moment to complete before reading.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := readNotifierCache(stalePath); ok {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	_ = h2.WaitNotice()
	if hits.Load() != 1 {
		t.Fatalf("expected 1 background fetch on cache miss, got %d", hits.Load())
	}
	cached, ok := readNotifierCache(stalePath)
	if !ok || cached.LatestTag != "v0.11.0" {
		t.Fatalf("expected refreshed cache v0.11.0, got %+v (ok=%v)", cached, ok)
	}
}
