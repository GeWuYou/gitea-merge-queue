package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/GeWuYou/mergerail/internal/updater"
)

func (e *Executor) defaultCleanup() bool {
	if e.cleanupDefault != nil {
		return *e.cleanupDefault
	}
	return true
}

func (e *Executor) cleanupOldArtifacts(ctx context.Context, rollbackName, oldImageID string) updater.CleanupSummary {
	var summary updater.CleanupSummary

	removedContainers := map[string]struct{}{}
	e.removeContainerForCleanup(ctx, rollbackName, "rollback", &summary, removedContainers)

	containers := e.removeOrphanRollbackContainers(ctx, rollbackName, &summary, removedContainers)

	newImageID, ok := e.resolveActiveImageID(ctx, &summary)
	if !ok {
		return summary
	}

	inUseImageIDs := collectInUseImageIDs(newImageID, containers, removedContainers)
	e.cleanupOldImages(ctx, oldImageID, inUseImageIDs, &summary)
	return summary
}

func (e *Executor) removeContainerForCleanup(
	ctx context.Context,
	name, label string,
	summary *updater.CleanupSummary,
	removed map[string]struct{},
) {
	if err := e.docker.RemoveContainer(ctx, name, true); err != nil {
		e.logger.Warn("failed to remove "+label+" container", "container", name, "error", err)
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("remove %s container %s: %v", label, name, err))
		return
	}
	summary.RemovedContainers++
	removed[name] = struct{}{}
}

func (e *Executor) removeOrphanRollbackContainers(
	ctx context.Context,
	rollbackName string,
	summary *updater.CleanupSummary,
	removed map[string]struct{},
) []ContainerSummary {
	orphanRe := regexp.MustCompile(`^` + regexp.QuoteMeta(e.targetContainer) + `-rollback-[0-9]+$`)
	containers, err := e.docker.ListContainers(ctx, true)
	if err != nil {
		e.logger.Warn("failed to list containers for orphan rollback cleanup", "error", err)
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("list containers: %v", err))
		return nil
	}
	for _, c := range containers {
		matchedName := matchOrphanRollbackName(c, rollbackName, orphanRe)
		if matchedName == "" {
			continue
		}
		e.removeContainerForCleanup(ctx, matchedName, "orphan", summary, removed)
	}
	return containers
}

func matchOrphanRollbackName(c ContainerSummary, rollbackName string, orphanRe *regexp.Regexp) string {
	if strings.EqualFold(strings.TrimSpace(c.State), "running") {
		return ""
	}
	matchedName := ""
	for _, rawName := range c.Names {
		name := strings.TrimPrefix(strings.TrimSpace(rawName), "/")
		if name == rollbackName {
			return ""
		}
		if orphanRe.MatchString(name) {
			matchedName = name
		}
	}
	return matchedName
}

func (e *Executor) resolveActiveImageID(ctx context.Context, summary *updater.CleanupSummary) (string, bool) {
	newInspect, err := e.docker.InspectContainer(ctx, e.targetContainer)
	if err != nil {
		e.logger.Warn("failed to inspect updated container before image cleanup", "container", e.targetContainer, "error", err)
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("inspect updated container: %v", err))
		return "", false
	}
	newImageID := strings.TrimSpace(newInspect.Image)
	if newImageID == "" {
		e.logger.Warn("updated container inspect returned empty image ID; skipping image cleanup")
		summary.Warnings = append(summary.Warnings, "updated container image ID unavailable; skipped image cleanup")
		return "", false
	}
	return newImageID, true
}

func collectInUseImageIDs(
	newImageID string,
	containers []ContainerSummary,
	removedContainers map[string]struct{},
) map[string]struct{} {
	inUse := map[string]struct{}{newImageID: {}}
	for _, c := range containers {
		if containerWasRemoved(c, removedContainers) {
			continue
		}
		if cid := strings.TrimSpace(c.ImageID); cid != "" {
			inUse[cid] = struct{}{}
		}
	}
	return inUse
}

func containerWasRemoved(c ContainerSummary, removed map[string]struct{}) bool {
	for _, rawName := range c.Names {
		name := strings.TrimPrefix(strings.TrimSpace(rawName), "/")
		if _, ok := removed[name]; ok {
			return true
		}
	}
	return false
}

type imageCleanupDecision struct {
	refsToRemove []string
	hasForeign   bool
	isCandidate  bool
}

func (e *Executor) cleanupOldImages(
	ctx context.Context,
	oldImageID string,
	inUseImageIDs map[string]struct{},
	summary *updater.CleanupSummary,
) {
	images, err := e.docker.ListImages(ctx)
	if err != nil {
		e.logger.Warn("failed to list images for cleanup", "error", err)
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("list images: %v", err))
		return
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
		decision := classifyImageForCleanup(img, imgID, oldImageID, tagPrefix, digestPrefix, expectedSource)
		if !decision.isCandidate {
			continue
		}
		anyTagRemoved := e.removeImageRefs(ctx, decision.refsToRemove, summary)
		if decision.hasForeign {
			continue
		}
		e.removeImageByID(ctx, imgID, anyTagRemoved, summary)
	}
}

func classifyImageForCleanup(
	img ImageSummary,
	imgID, oldImageID, tagPrefix, digestPrefix, expectedSource string,
) imageCleanupDecision {
	var matchingTags, matchingDigestRefs []string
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

	hasMatchingDigest, hasForeignDigests := classifyRepoDigests(img.RepoDigests, digestPrefix)
	refsToRemove := append(matchingTags, matchingDigestRefs...)
	imgSource := strings.TrimRight(strings.TrimSpace(img.Labels["org.opencontainers.image.source"]), "/")
	matchesDanglingSource := len(refsToRemove) == 0 && !hasForeignTags && !hasMatchingDigest && !hasForeignDigests &&
		expectedSource != "" && strings.EqualFold(imgSource, expectedSource)

	isCandidate := (oldImageID != "" && imgID == oldImageID) || len(refsToRemove) > 0 || hasMatchingDigest || matchesDanglingSource
	return imageCleanupDecision{
		refsToRemove: refsToRemove,
		hasForeign:   hasForeignTags || hasForeignDigests,
		isCandidate:  isCandidate,
	}
}

func classifyRepoDigests(repoDigests []string, digestPrefix string) (hasMatching, hasForeign bool) {
	for _, rawDigest := range repoDigests {
		dig := strings.TrimSpace(rawDigest)
		if dig == "" || dig == "<none>@<none>" {
			continue
		}
		if strings.HasPrefix(dig, digestPrefix) {
			hasMatching = true
		} else {
			hasForeign = true
		}
	}
	return hasMatching, hasForeign
}

func (e *Executor) removeImageRefs(ctx context.Context, refs []string, summary *updater.CleanupSummary) bool {
	anyRemoved := false
	for _, ref := range refs {
		removed, conflict, rmErr := e.docker.RemoveImage(ctx, ref)
		if rmErr != nil {
			e.logger.Warn("failed to untag old image", "ref", ref, "error", rmErr)
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("remove image ref %s: %v", ref, rmErr))
			continue
		}
		if !conflict && removed {
			anyRemoved = true
		}
	}
	return anyRemoved
}

func (e *Executor) removeImageByID(ctx context.Context, imgID string, anyTagRemoved bool, summary *updater.CleanupSummary) {
	idRemoved, idConflict, rmErr := e.docker.RemoveImage(ctx, imgID)
	if rmErr != nil {
		e.logger.Warn("failed to remove old image", "image_id", imgID, "error", rmErr)
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("remove image %s: %v", imgID, rmErr))
		return
	}
	if idRemoved || (anyTagRemoved && !idConflict) {
		summary.RemovedImages++
	}
}

// sourceURLForAllowedImage derives the canonical GitHub OCI source label for ghcr.io/<owner>/<repo> images.
func sourceURLForAllowedImage(allowedImage string) string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(allowedImage), "/"), "/")
	if len(parts) != 3 || !strings.EqualFold(parts[0], "ghcr.io") || parts[1] == "" || parts[2] == "" {
		return ""
	}
	return strings.ToLower("https://github.com/" + parts[1] + "/" + parts[2])
}
