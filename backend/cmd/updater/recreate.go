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

	pullCtx, cancelPull := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelPull()
	if err := e.docker.PullImage(pullCtx, p.ImageRef); err != nil {
		return e.failStatus(status, "Failed to pull verified container image", err)
	}
	if tag := strings.TrimSpace(p.TargetTag); tag != "" {
		_ = e.docker.TagImage(pullCtx, p.ImageRef, e.allowedImage, tag)
		if !strings.Contains(tag, "-") {
			_ = e.docker.TagImage(pullCtx, p.ImageRef, e.allowedImage, "latest")
		}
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

	renamed := false
	newCreated := false
	rollback := func(reason string, cause error) updater.OperationStatus {
		e.logger.Error("self-update failed; executing automatic rollback", "reason", reason, "error", cause)
		rbCtx, cancelRB := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancelRB()
		if newCreated {
			_ = e.docker.StopContainer(rbCtx, e.targetContainer, 5)
			_ = e.docker.RemoveContainer(rbCtx, e.targetContainer, true)
		}
		if renamed {
			_ = e.docker.RenameContainer(rbCtx, rollbackName, e.targetContainer)
		}
		if startErr := e.docker.StartContainer(rbCtx, e.targetContainer); startErr != nil {
			return e.failStatus(status, reason+" (rollback start also failed)", fmt.Errorf("%w; rollback: %w", cause, startErr))
		}
		status.State = updater.StateRolledBack
		status.Progress = 100
		status.Message = fmt.Sprintf("%s; automatically rolled back to %s", reason, p.FromVersion)
		status.Error = cause.Error()
		status.UpdatedAt = time.Now().UTC()
		e.writeStatus(status)
		return status
	}

	if err := e.docker.RenameContainer(opCtx, e.targetContainer, rollbackName); err != nil {
		return rollback("Failed to stage old container for rollback", err)
	}
	renamed = true

	newID, err := e.docker.CreateContainer(opCtx, e.targetContainer, createBody)
	if err != nil {
		return rollback("Failed to create updated container", err)
	}
	newCreated = true

	for _, netAttach := range extraNets {
		if err := e.docker.ConnectNetwork(opCtx, netAttach.name, newID, netAttach.ep); err != nil {
			return rollback("Failed to attach container network "+netAttach.name, err)
		}
	}

	if err := e.docker.StartContainer(opCtx, e.targetContainer); err != nil {
		return rollback("Failed to start updated container", err)
	}

	status.State = updater.StateVerifying
	status.Progress = 80
	status.Message = fmt.Sprintf("Waiting for %s health check to report version %s", e.targetContainer, p.TargetVersion)
	e.writeStatus(status)

	if err := e.waitForHealthyVersion(ctx, p.TargetVersion); err != nil {
		return rollback("Updated container failed health verification", err)
	}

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

func (e *Executor) defaultCleanup() bool {
	if e.cleanupDefault != nil {
		return *e.cleanupDefault
	}
	return true
}

func (e *Executor) cleanupOldArtifacts(ctx context.Context, rollbackName, oldImageID string) updater.CleanupSummary {
	var summary updater.CleanupSummary

	removedContainers := map[string]struct{}{}
	if err := e.docker.RemoveContainer(ctx, rollbackName, true); err != nil {
		e.logger.Warn("failed to remove rollback container", "container", rollbackName, "error", err)
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("remove rollback container %s: %v", rollbackName, err))
	} else {
		summary.RemovedContainers++
		removedContainers[rollbackName] = struct{}{}
	}

	orphanRe := regexp.MustCompile(`^` + regexp.QuoteMeta(e.targetContainer) + `-rollback-[0-9]+$`)
	containers, err := e.docker.ListContainers(ctx, true)
	if err != nil {
		e.logger.Warn("failed to list containers for orphan rollback cleanup", "error", err)
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("list containers: %v", err))
	} else {
		for _, c := range containers {
			if strings.EqualFold(strings.TrimSpace(c.State), "running") {
				continue
			}
			matchedName := ""
			for _, rawName := range c.Names {
				name := strings.TrimPrefix(strings.TrimSpace(rawName), "/")
				if name == rollbackName {
					matchedName = ""
					break
				}
				if orphanRe.MatchString(name) {
					matchedName = name
				}
			}
			if matchedName == "" {
				continue
			}
			if rmErr := e.docker.RemoveContainer(ctx, matchedName, true); rmErr != nil {
				e.logger.Warn("failed to remove orphan rollback container", "container", matchedName, "error", rmErr)
				summary.Warnings = append(summary.Warnings, fmt.Sprintf("remove orphan container %s: %v", matchedName, rmErr))
			} else {
				summary.RemovedContainers++
				removedContainers[matchedName] = struct{}{}
			}
		}
	}

	newInspect, err := e.docker.InspectContainer(ctx, e.targetContainer)
	if err != nil {
		e.logger.Warn("failed to inspect updated container before image cleanup", "container", e.targetContainer, "error", err)
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("inspect updated container: %v", err))
		return summary
	}
	newImageID := strings.TrimSpace(newInspect.Image)
	if newImageID == "" {
		e.logger.Warn("updated container inspect returned empty image ID; skipping image cleanup")
		summary.Warnings = append(summary.Warnings, "updated container image ID unavailable; skipped image cleanup")
		return summary
	}

	inUseImageIDs := map[string]struct{}{newImageID: {}}
	for _, c := range containers {
		wasRemoved := false
		for _, rawName := range c.Names {
			name := strings.TrimPrefix(strings.TrimSpace(rawName), "/")
			if _, ok := removedContainers[name]; ok {
				wasRemoved = true
				break
			}
		}
		if wasRemoved {
			continue
		}
		if cid := strings.TrimSpace(c.ImageID); cid != "" {
			inUseImageIDs[cid] = struct{}{}
		}
	}

	images, err := e.docker.ListImages(ctx)
	if err != nil {
		e.logger.Warn("failed to list images for cleanup", "error", err)
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("list images: %v", err))
		return summary
	}

	tagPrefix := strings.TrimSpace(e.allowedImage) + ":"
	digestPrefix := strings.TrimSpace(e.allowedImage) + "@"
	expectedSource := sourceURLForAllowedImage(e.allowedImage)
	for _, img := range images {
		imgID := strings.TrimSpace(img.ID)
		if imgID == "" {
			continue
		}
		if _, inUse := inUseImageIDs[imgID]; inUse {
			continue
		}
		var matchingTags []string
		var matchingDigestRefs []string
		hasForeignTags := false
		for _, rawTag := range img.RepoTags {
			tag := strings.TrimSpace(rawTag)
			if tag == "" || tag == "<none>:<none>" {
				continue
			}
			switch {
			case strings.HasPrefix(tag, tagPrefix):
				matchingTags = append(matchingTags, tag)
			case strings.HasPrefix(tag, digestPrefix):
				// Docker 29+ containerd image store includes pulled-by-digest refs in RepoTags.
				matchingDigestRefs = append(matchingDigestRefs, tag)
			default:
				hasForeignTags = true
			}
		}
		hasMatchingDigest := false
		hasForeignDigests := false
		for _, rawDigest := range img.RepoDigests {
			dig := strings.TrimSpace(rawDigest)
			if dig == "" || dig == "<none>@<none>" {
				continue
			}
			if strings.HasPrefix(dig, digestPrefix) {
				hasMatchingDigest = true
			} else {
				hasForeignDigests = true
			}
		}
		refsToRemove := append(matchingTags, matchingDigestRefs...)
		imgSource := strings.TrimRight(strings.TrimSpace(img.Labels["org.opencontainers.image.source"]), "/")
		matchesDanglingSource := len(refsToRemove) == 0 && !hasForeignTags && !hasMatchingDigest && !hasForeignDigests &&
			expectedSource != "" && strings.EqualFold(imgSource, expectedSource)

		isCandidate := (oldImageID != "" && imgID == oldImageID) || len(refsToRemove) > 0 || hasMatchingDigest || matchesDanglingSource
		if !isCandidate {
			continue
		}

		anyTagRemoved := false
		for _, ref := range refsToRemove {
			removed, conflict, rmErr := e.docker.RemoveImage(ctx, ref)
			if rmErr != nil {
				e.logger.Warn("failed to untag old image", "ref", ref, "error", rmErr)
				summary.Warnings = append(summary.Warnings, fmt.Sprintf("remove image ref %s: %v", ref, rmErr))
				continue
			}
			if conflict {
				continue
			}
			if removed {
				anyTagRemoved = true
			}
		}
		if hasForeignTags || hasForeignDigests {
			continue
		}
		idRemoved, idConflict, rmErr := e.docker.RemoveImage(ctx, imgID)
		if rmErr != nil {
			e.logger.Warn("failed to remove old image", "image_id", imgID, "error", rmErr)
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("remove image %s: %v", imgID, rmErr))
			continue
		}
		if idRemoved || (anyTagRemoved && !idConflict) {
			summary.RemovedImages++
		}
	}
	return summary
}

// sourceURLForAllowedImage derives the canonical GitHub OCI source label for ghcr.io/<owner>/<repo> images.
func sourceURLForAllowedImage(allowedImage string) string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(allowedImage), "/"), "/")
	if len(parts) != 3 || !strings.EqualFold(parts[0], "ghcr.io") || parts[1] == "" || parts[2] == "" {
		return ""
	}
	return strings.ToLower("https://github.com/" + parts[1] + "/" + parts[2])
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
		if err := e.probeHealth(ctx, wantNorm); err == nil {
			return nil
		} else {
			lastErr = err
		}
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
	tmpPath := filepath.Join(e.stateDir, "status.json.tmp")
	finalPath := filepath.Join(e.stateDir, "status.json")
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		e.logger.Warn("write temp status failed", "error", err)
		return
	}
	syncOwnershipFromParent(parentDir, tmpPath)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		e.logger.Warn("commit status failed", "error", err)
		return
	}
	syncOwnershipFromParent(parentDir, finalPath)
}
