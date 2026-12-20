package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type stubBackupStore struct {
	calledPath string
}

func (s *stubBackupStore) Backup(_ context.Context, destPath string) error {
	s.calledPath = destPath
	if err := os.MkdirAll(filepath.Dir(destPath), 0o750); err != nil {
		return err
	}
	return os.WriteFile(destPath, []byte("sqlite-backup"), 0o600)
}

func newTestReleaseFixtureServer(t *testing.T, digest string) *httptest.Server {
	t.Helper()
	manifest := ReleaseManifest{
		SchemaVersion: 1,
		Version:       "0.2.0",
		ReleaseTag:    "v0.2.0",
		Channel:       "stable",
	}
	manifest.Images.Server = ManifestImage{
		Image:     "ghcr.io/gewuyou/mergerail",
		Tag:       "v0.2.0",
		Digest:    digest,
		Reference: "ghcr.io/gewuyou/mergerail@" + digest,
	}
	manifestBytes, _ := json.Marshal(manifest)
	sum := sha256.Sum256(manifestBytes)
	shaText := hex.EncodeToString(sum[:]) + "  release-manifest.json\n"

	var ghSrv *httptest.Server
	ghSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/GeWuYou/mergerail/releases":
			rels := []githubRelease{
				{
					TagName:     "v0.3.0-beta.1",
					Prerelease:  true,
					Body:        "beta",
					PublishedAt: time.Now().UTC(),
				},
				{
					TagName:     "v0.2.0",
					Prerelease:  false,
					HTMLURL:     "https://github.com/GeWuYou/mergerail/releases/tag/v0.2.0",
					Body:        "## What's Changed\n- Aruhaia-grade UI redesign",
					PublishedAt: time.Now().UTC(),
					Assets: []githubAsset{
						{Name: manifestAssetName, BrowserDownloadURL: ghSrv.URL + "/assets/release-manifest.json"},
						{Name: manifestShaAssetName, BrowserDownloadURL: ghSrv.URL + "/assets/release-manifest.json.sha256"},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(rels)
		case "/assets/release-manifest.json":
			_, _ = w.Write(manifestBytes)
		case "/assets/release-manifest.json.sha256":
			_, _ = w.Write([]byte(shaText))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	return ghSrv
}

func assertCleanupPolicyPropagation(t *testing.T, svc *Service, receivedPayload *ApplyPayload) {
	t.Helper()
	ctx := context.Background()
	if err := svc.WriteStatus(OperationStatus{State: StateIdle}); err != nil {
		t.Fatalf("reset status: %v", err)
	}

	svc.ApplyRuntimeConfig(true, "stable", false)
	if svc.GetInfo(ctx, 0).CleanupOldArtifacts {
		t.Fatal("expected CleanupOldArtifacts=false after ApplyRuntimeConfig")
	}
	if _, err := svc.Apply(ctx, ApplyRequest{TargetVersion: "0.2.0"}, 0); err != nil {
		t.Fatalf("apply with runtime cleanup=false: %v", err)
	}
	if receivedPayload.CleanupOldArtifacts == nil || *receivedPayload.CleanupOldArtifacts {
		t.Fatalf("expected payload cleanup_old_artifacts=false from runtime config, got %+v", receivedPayload.CleanupOldArtifacts)
	}

	if err := svc.WriteStatus(OperationStatus{State: StateIdle}); err != nil {
		t.Fatalf("reset status: %v", err)
	}

	overrideTrue := true
	if _, err := svc.Apply(ctx, ApplyRequest{TargetVersion: "0.2.0", CleanupOldArtifacts: &overrideTrue}, 0); err != nil {
		t.Fatalf("apply with per-request cleanup override=true: %v", err)
	}
	if receivedPayload.CleanupOldArtifacts == nil || !*receivedPayload.CleanupOldArtifacts {
		t.Fatalf("expected per-request override cleanup_old_artifacts=true, got %+v", receivedPayload.CleanupOldArtifacts)
	}
}

func TestUpdaterDiscoveryVerificationAndApply(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	ghSrv := newTestReleaseFixtureServer(t, digest)
	defer ghSrv.Close()

	var receivedSig string
	var receivedAuth string
	var receivedPayload ApplyPayload
	execSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		receivedSig = r.Header.Get("X-MergeRail-Signature")
		raw, _ := io.ReadAll(r.Body)
		if "sha256="+SignPayload(raw, "shared-secret") != receivedSig {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.Unmarshal(raw, &receivedPayload)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer execSrv.Close()

	tmpDir := t.TempDir()
	bStore := &stubBackupStore{}
	svc := NewService(Options{
		Build: BuildInfo{
			Version:   "v0.1.0",
			GitCommit: "abc1234",
			BuildTime: "2026-12-19T00:00:00Z",
		},
		CheckEnabled:  true,
		Repo:          "GeWuYou/mergerail",
		Channel:       "stable",
		GitHubAPIBase: ghSrv.URL,
		ExecutorURL:   execSrv.URL,
		ExecutorToken: "shared-secret",
		ExecutorMode:  "sidecar",
		StateDir:      filepath.Join(tmpDir, "update"),
		BackupDir:     filepath.Join(tmpDir, "backups"),
		Store:         bStore,
	})

	ctx := context.Background()
	info := svc.GetInfo(ctx, 1)
	if !info.UpdateAvailable || info.LatestVersion != "0.2.0" || !info.ManifestVerified || !info.CanApply || !info.CleanupOldArtifacts {
		t.Fatalf("unexpected update info: %+v", info)
	}

	// Busy queue rejected unless forced.
	if _, err := svc.Apply(ctx, ApplyRequest{TargetVersion: "0.2.0"}, 1); !errors.Is(err, ErrQueueBusy) {
		t.Fatalf("expected ErrQueueBusy, got %v", err)
	}

	// Forced apply succeeds, runs SQLite backup, and dispatches HMAC-signed payload.
	op, err := svc.Apply(ctx, ApplyRequest{TargetVersion: "0.2.0", ForceWhenBusy: true}, 1)
	if err != nil {
		t.Fatalf("apply update: %v", err)
	}
	if op.State != StatePulling || op.TargetVersion != "0.2.0" {
		t.Fatalf("unexpected operation status: %+v", op)
	}
	if bStore.calledPath == "" {
		t.Fatal("expected pre-update sqlite backup to run")
	}
	if receivedAuth != "Bearer shared-secret" || receivedPayload.ImageDigest != digest {
		t.Fatalf("executor received unexpected payload: auth=%q payload=%+v", receivedAuth, receivedPayload)
	}
	if receivedPayload.CleanupOldArtifacts == nil || !*receivedPayload.CleanupOldArtifacts {
		t.Fatalf("expected default cleanup_old_artifacts=true in payload, got %+v", receivedPayload.CleanupOldArtifacts)
	}

	assertCleanupPolicyPropagation(t, svc, &receivedPayload)
}

func TestUpdaterTamperedManifestRejected(t *testing.T) {
	var ghSrv *httptest.Server
	ghSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/GeWuYou/mergerail/releases":
			_ = json.NewEncoder(w).Encode([]githubRelease{
				{
					TagName: "v0.2.0",
					Assets: []githubAsset{
						{Name: manifestAssetName, BrowserDownloadURL: ghSrv.URL + "/m"},
						{Name: manifestShaAssetName, BrowserDownloadURL: ghSrv.URL + "/s"},
					},
				},
			})
		case "/m":
			_, _ = w.Write([]byte(`{"schema_version":1}`))
		case "/s":
			_, _ = w.Write([]byte(strings.Repeat("0", 64) + "  release-manifest.json\n"))
		}
	}))
	defer ghSrv.Close()

	svc := NewService(Options{
		Build:         BuildInfo{Version: "v0.1.0"},
		CheckEnabled:  true,
		GitHubAPIBase: ghSrv.URL,
		ExecutorURL:   "http://updater:8091/apply",
		ExecutorMode:  "sidecar",
		StateDir:      t.TempDir(),
	})
	info := svc.GetInfo(context.Background(), 0)
	if info.ManifestVerified || info.CanApply {
		t.Fatalf("tampered manifest must not verify: %+v", info)
	}
}

func TestUpdaterStatusChangeAndUpdateAvailableCallbacks(t *testing.T) {
	digest := "sha256:" + strings.Repeat("b", 64)
	manifest := ReleaseManifest{
		SchemaVersion: 1,
		Version:       "0.2.0",
		ReleaseTag:    "v0.2.0",
		Channel:       "stable",
	}
	manifest.Images.Server = ManifestImage{
		Image:     "ghcr.io/gewuyou/mergerail",
		Tag:       "v0.2.0",
		Digest:    digest,
		Reference: "ghcr.io/gewuyou/mergerail@" + digest,
	}
	manifestBytes, _ := json.Marshal(manifest)
	sum := sha256.Sum256(manifestBytes)
	shaText := hex.EncodeToString(sum[:]) + "  release-manifest.json\n"

	var ghSrv *httptest.Server
	ghSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/GeWuYou/mergerail/releases":
			_ = json.NewEncoder(w).Encode([]githubRelease{
				{
					TagName: "v0.2.0",
					HTMLURL: "https://github.com/GeWuYou/mergerail/releases/tag/v0.2.0",
					Assets: []githubAsset{
						{Name: manifestAssetName, BrowserDownloadURL: ghSrv.URL + "/m"},
						{Name: manifestShaAssetName, BrowserDownloadURL: ghSrv.URL + "/s"},
					},
				},
			})
		case "/m":
			_, _ = w.Write(manifestBytes)
		case "/s":
			_, _ = w.Write([]byte(shaText))
		}
	}))
	defer ghSrv.Close()

	execSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer execSrv.Close()

	statusChanges := 0
	updateAvailable := 0
	svc := NewService(Options{
		Build:         BuildInfo{Version: "v0.1.0"},
		CheckEnabled:  true,
		GitHubAPIBase: ghSrv.URL,
		ExecutorURL:   execSrv.URL,
		ExecutorMode:  "sidecar",
		StateDir:      t.TempDir(),
		CheckCooldown: time.Hour,
	}).WithStatusChangeCallback(func() {
		statusChanges++
	}).WithUpdateAvailableCallback(func(_, _, _ string) {
		updateAvailable++
	})

	ctx := context.Background()
	svc.ForceCheck(ctx, 0)
	if statusChanges != 1 || updateAvailable != 1 {
		t.Fatalf("after first ForceCheck: statusChanges=%d updateAvailable=%d, want 1, 1", statusChanges, updateAvailable)
	}
	// Second ForceCheck within cooldown must not trigger status change.
	svc.ForceCheck(ctx, 0)
	if statusChanges != 1 {
		t.Fatalf("cooldown ForceCheck should not fire statusChanges, got %d", statusChanges)
	}

	if _, err := svc.Apply(ctx, ApplyRequest{TargetVersion: "0.2.0"}, 0); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if statusChanges < 3 {
		t.Fatalf("expected Apply to fire statusChanges for BackingUp + Pulling, got %d", statusChanges)
	}
}
