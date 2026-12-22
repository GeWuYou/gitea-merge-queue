package main

import (
	"context"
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

	"github.com/GeWuYou/mergerail/internal/updater"
)

var shaDigestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// Executor performs single-flight pull, clone-recreate, health verification, and rollback.
type Executor struct {
	docker          *DockerClient
	healthClient    *http.Client
	targetContainer string
	allowedImage    string
	healthURL       string
	stateDir        string
	cleanupDefault  *bool
	healthTimeout   time.Duration
	pollInterval    time.Duration
	logger          *slog.Logger

	mu      sync.Mutex
	running bool
}

// ValidatePayload enforces the strict allowlisted image prefix and immutable sha256 digest contract.
func (e *Executor) ValidatePayload(p updater.ApplyPayload) error {
	if strings.TrimSpace(p.OperationID) == "" {
		return errors.New("operation_id is required")
	}
	if strings.TrimSpace(p.TargetVersion) == "" {
		return errors.New("target_version is required")
	}
	if !shaDigestRe.MatchString(p.ImageDigest) {
		return fmt.Errorf("invalid image_digest %q", p.ImageDigest)
	}
	expectedRef := e.allowedImage + "@" + p.ImageDigest
	if p.ImageRef != expectedRef {
		return fmt.Errorf("image_ref %q does not match allowed image %q", p.ImageRef, expectedRef)
	}
	return nil
}

// StartAsync begins an update in the background; returns false if another update is already active.
func (e *Executor) StartAsync(p updater.ApplyPayload) bool {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return false
	}
	e.running = true
	e.mu.Unlock()

	go func() {
		defer func() {
			e.mu.Lock()
			e.running = false
			e.mu.Unlock()
		}()
		e.Execute(context.Background(), p)
	}()
	return true
}

// Execute runs the full update pipeline synchronously and writes terminal status to status.json.
func (e *Executor) Execute(ctx context.Context, p updater.ApplyPayload) updater.OperationStatus {
	started := time.Now().UTC()
	status := updater.OperationStatus{
		OperationID:   p.OperationID,
		State:         updater.StatePulling,
		Progress:      30,
		FromVersion:   p.FromVersion,
		TargetVersion: p.TargetVersion,
		Message:       fmt.Sprintf("Pulling verified image %s", p.ImageDigest[:19]),
		BackupPath:    p.BackupPath,
		StartedAt:     &started,
		UpdatedAt:     started,
	}
	e.writeStatus(status)

	if err := e.pullAndTagImage(ctx, p); err != nil {
		return e.failStatus(status, "Failed to pull verified container image", err)
	}

	status.State = updater.StateRecreating
	status.Progress = 55
	status.Message = fmt.Sprintf("Recreating container %s with %s", e.targetContainer, p.TargetTag)
	e.writeStatus(status)

	opCtx, cancelOp := context.WithTimeout(ctx, 2*time.Minute)
	defer cancelOp()

	inspect, err := e.docker.InspectContainer(opCtx, e.targetContainer)
	if err != nil {
		return e.failStatus(status, "Failed to inspect target container", err)
	}
	oldImageID := strings.TrimSpace(inspect.Image)
	createBody, extraNets := buildCreatePayload(inspect, p.ImageRef)
	rollbackName := fmt.Sprintf("%s-rollback-%d", e.targetContainer, time.Now().UTC().Unix())

	if err := e.docker.StopContainer(opCtx, e.targetContainer, 15); err != nil {
		return e.failStatus(status, "Failed to stop running container", err)
	}

	state := &recreateState{rollbackName: rollbackName}
	if reason, err := e.swapAndStartContainer(opCtx, createBody, extraNets, state); err != nil {
		return e.rollbackContainer(status, p.FromVersion, state, reason, err)
	}

	status.State = updater.StateVerifying
	status.Progress = 80
	status.Message = fmt.Sprintf("Waiting for %s health check to report version %s", e.targetContainer, p.TargetVersion)
	e.writeStatus(status)

	if err := e.waitForHealthyVersion(ctx, p.TargetVersion); err != nil {
		return e.rollbackContainer(status, p.FromVersion, state, "Updated container failed health verification", err)
	}

	return e.finalizeUpdate(status, p, rollbackName, oldImageID)
}

type recreateState struct {
	rollbackName string
	renamed      bool
	newCreated   bool
}

func (e *Executor) pullAndTagImage(ctx context.Context, p updater.ApplyPayload) error {
	pullCtx, cancelPull := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelPull()
	if err := e.docker.PullImage(pullCtx, p.ImageRef); err != nil {
		return err
	}
	if tag := strings.TrimSpace(p.TargetTag); tag != "" {
		_ = e.docker.TagImage(pullCtx, p.ImageRef, e.allowedImage, tag)
		if !strings.Contains(tag, "-") {
			_ = e.docker.TagImage(pullCtx, p.ImageRef, e.allowedImage, "latest")
		}
	}
	return nil
}

func (e *Executor) swapAndStartContainer(
	ctx context.Context,
	createBody map[string]any,
	extraNets []extraNetwork,
	state *recreateState,
) (string, error) {
	if err := e.docker.RenameContainer(ctx, e.targetContainer, state.rollbackName); err != nil {
		return "Failed to stage old container for rollback", err
	}
	state.renamed = true

	newID, err := e.docker.CreateContainer(ctx, e.targetContainer, createBody)
	if err != nil {
		return "Failed to create updated container", err
	}
	state.newCreated = true

	for _, netAttach := range extraNets {
		if err := e.docker.ConnectNetwork(ctx, netAttach.name, newID, netAttach.ep); err != nil {
			return "Failed to attach container network " + netAttach.name, err
		}
	}

	if err := e.docker.StartContainer(ctx, e.targetContainer); err != nil {
		return "Failed to start updated container", err
	}
	return "", nil
}

func (e *Executor) rollbackContainer(
	status updater.OperationStatus,
	fromVersion string,
	state *recreateState,
	reason string,
	cause error,
) updater.OperationStatus {
	e.logger.Error("self-update failed; executing automatic rollback", "reason", reason, "error", cause)
	rbCtx, cancelRB := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancelRB()
	if state.newCreated {
		_ = e.docker.StopContainer(rbCtx, e.targetContainer, 5)
		_ = e.docker.RemoveContainer(rbCtx, e.targetContainer, true)
	}
	if state.renamed {
		_ = e.docker.RenameContainer(rbCtx, state.rollbackName, e.targetContainer)
	}
	if startErr := e.docker.StartContainer(rbCtx, e.targetContainer); startErr != nil {
		return e.failStatus(status, reason+" (rollback start also failed)", fmt.Errorf("%w; rollback: %w", cause, startErr))
	}
	status.State = updater.StateRolledBack
	status.Progress = 100
	status.Message = fmt.Sprintf("%s; automatically rolled back to %s", reason, fromVersion)
	status.Error = cause.Error()
	status.UpdatedAt = time.Now().UTC()
	e.writeStatus(status)
	return status
}

func (e *Executor) finalizeUpdate(
	status updater.OperationStatus,
	p updater.ApplyPayload,
	rollbackName, oldImageID string,
) updater.OperationStatus {
	shouldCleanup := e.defaultCleanup()
	if p.CleanupOldArtifacts != nil {
		shouldCleanup = *p.CleanupOldArtifacts
	}
	if !shouldCleanup {
		status.CleanupSummary = &updater.CleanupSummary{Skipped: true}
		status.State = updater.StateSucceeded
		status.Progress = 100
		status.Message = fmt.Sprintf("Successfully updated to %s (retained previous container & image)", p.TargetTag)
		status.Error = ""
		status.UpdatedAt = time.Now().UTC()
		e.writeStatus(status)
		return status
	}

	cleanCtx, cancelClean := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelClean()
	summary := e.cleanupOldArtifacts(cleanCtx, rollbackName, oldImageID)
	status.CleanupSummary = &summary
	status.State = updater.StateSucceeded
	status.Progress = 100
	status.Message = fmt.Sprintf("Successfully updated to %s", p.TargetTag)
	status.Error = ""
	status.UpdatedAt = time.Now().UTC()
	e.writeStatus(status)
	return status
}

type extraNetwork struct {
	name string
	ep   EndpointConfig
}

func buildCreatePayload(inspect ContainerInspect, newImage string) (map[string]any, []extraNetwork) {
	body := make(map[string]any, len(inspect.Config)+2)
	shortID := inspect.ID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	for k, v := range inspect.Config {
		if k == "Hostname" {
			if hs, ok := v.(string); ok && shortID != "" && hs == shortID {
				continue
			}
		}
		body[k] = v
	}
	body["Image"] = newImage
	if inspect.HostConfig != nil {
		body["HostConfig"] = inspect.HostConfig
	}

	netNames := make([]string, 0, len(inspect.NetworkSettings.Networks))
	for name := range inspect.NetworkSettings.Networks {
		netNames = append(netNames, name)
	}
	sort.Strings(netNames)

	var extras []extraNetwork
	if len(netNames) > 0 {
		primary := netNames[0]
		body["NetworkingConfig"] = map[string]any{
			"EndpointsConfig": map[string]EndpointConfig{
				primary: sanitizeEndpoint(inspect.NetworkSettings.Networks[primary], shortID),
			},
		}
		for _, name := range netNames[1:] {
			extras = append(extras, extraNetwork{
				name: name,
				ep:   sanitizeEndpoint(inspect.NetworkSettings.Networks[name], shortID),
			})
		}
	}
	return body, extras
}

func sanitizeEndpoint(ep EndpointConfig, oldShortID string) EndpointConfig {
	out := EndpointConfig{IPAMConfig: ep.IPAMConfig}
	for _, a := range ep.Aliases {
		if oldShortID != "" && a == oldShortID {
			continue
		}
		out.Aliases = append(out.Aliases, a)
	}
	return out
}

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
	return nil
}

func (e *Executor) failStatus(st updater.OperationStatus, msg string, err error) updater.OperationStatus {
	st.State = updater.StateFailed
	st.Progress = 100
	st.Message = msg
	st.Error = err.Error()
	st.UpdatedAt = time.Now().UTC()
	e.writeStatus(st)
	return st
}

func (e *Executor) writeStatus(st updater.OperationStatus) {
	if strings.TrimSpace(e.stateDir) == "" {
		return
	}
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = time.Now().UTC()
	}
	parentDir := filepath.Dir(e.stateDir)
	if err := os.MkdirAll(e.stateDir, 0o750); err != nil {
		e.logger.Warn("create update state dir failed", "error", err)
		return
	}
	syncOwnershipFromParent(parentDir, e.stateDir)
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	tmpFile, err := os.CreateTemp(e.stateDir, "status.json.*.tmp")
	if err != nil {
		e.logger.Warn("create temp status failed", "error", err)
		return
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
		e.logger.Warn("chmod temp status failed", "error", err)
		return
	}
	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		e.logger.Warn("write temp status failed", "error", err)
		return
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		e.logger.Warn("sync temp status failed", "error", err)
		return
	}
	if err := tmpFile.Close(); err != nil {
		e.logger.Warn("close temp status failed", "error", err)
		return
	}
	syncOwnershipFromParent(parentDir, tmpPath)
	finalPath := filepath.Join(e.stateDir, "status.json")
	if err := os.Rename(tmpPath, finalPath); err != nil {
		e.logger.Warn("commit status failed", "error", err)
		return
	}
	cleanupTmp = false
	syncOwnershipFromParent(parentDir, finalPath)
}
