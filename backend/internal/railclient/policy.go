package railclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

// PolicyPatch describes partial updates applied to GlobalPolicy via read-modify-write CAS.
type PolicyPatch struct {
	Enabled                            *bool
	DryRun                             *bool
	EnrollmentMode                     *string
	MergeMethod                        *string
	UpdateStyle                        *string
	DeleteBranchAfterMerge             *string
	OnActivePush                       *string
	CIQueueWaitTimeoutMin              *int
	CIEarlyFailFast                    *bool
	CIFlakyRetryMax                    *int
	CIFlakyRetryMaxFailedJobs          *int
	CIFlakyRetryJobPatterns            *[]string
	CancelSupersededMainCI             *bool
	CancelQueuedPRCI                   *bool
	PRCommandsEnabled                  *bool
	RequireApprovalsBeforeEnqueue      *bool
	AutoReadySkipFailedCI              *bool
	PreemptOnUrgent                    *bool
	FreezeWindows                      *[]generated.FreezeWindow
	AuthorPriorityWeights              *map[string]int
	BotAuthors                         *[]string
	BatchEnabled                       *bool
	BatchMaxSize                       *int
	BatchMinWaitSec                    *int
	BatchFallbackStrategy              *string
	BatchCommitStyle                   *string
	SpeculativeDepth                   *int
	RunnerBackpressureEnabled          *bool
	RunnerBackpressureWaitingThreshold *int
	Naming                             *generated.NamingTemplates
	RepoAllowlist                      *[]string
	RepoDenylist                       *[]string
}

// RepoOverridePatch describes partial updates applied to a repository policy override.
type RepoOverridePatch struct {
	Paused                             *bool
	DryRun                             *bool
	EnrollmentMode                     *string
	MergeMethod                        *string
	UpdateStyle                        *string
	DeleteBranchAfterMerge             *string
	RequiredChecksMode                 *string
	ExplicitRequiredChecks             *[]string
	OnActivePush                       *string
	CITimeoutMin                       *int
	CIQueueWaitTimeoutMin              *int
	CIEarlyFailFast                    *bool
	CIFlakyRetryMax                    *int
	CIFlakyRetryMaxFailedJobs          *int
	CIFlakyRetryJobPatterns            *[]string
	CancelSupersededMainCI             *bool
	CancelQueuedPRCI                   *bool
	PRCommandsEnabled                  *bool
	RequireApprovalsBeforeEnqueue      *bool
	AutoReadySkipFailedCI              *bool
	PreemptOnUrgent                    *bool
	FreezeWindows                      *[]generated.FreezeWindow
	Lanes                              *[]generated.QueueLane
	AuthorPriorityWeights              *map[string]int
	BotAuthors                         *[]string
	SupersededMainWorkflows            *[]string
	BatchEnabled                       *bool
	BatchMaxSize                       *int
	BatchMinWaitSec                    *int
	BatchFallbackStrategy              *string
	BatchCommitStyle                   *string
	SpeculativeDepth                   *int
	RunnerBackpressureEnabled          *bool
	RunnerBackpressureWaitingThreshold *int
	Naming                             *generated.NamingTemplates
}

// ApplyGlobalPolicyPatch returns a copy of cur with all non-nil fields from patch applied.
func ApplyGlobalPolicyPatch(cur generated.GlobalPolicy, patch PolicyPatch) generated.GlobalPolicy {
	next := cur
	applyGlobalPolicyCorePatch(&next, patch)
	applyGlobalPolicyBatchPatch(&next, patch)
	return next
}

// ApplyRepoOverridePatch returns a copy of cur with all non-nil fields from patch applied.
func ApplyRepoOverridePatch(cur generated.RepoOverride, patch RepoOverridePatch) generated.RepoOverride {
	next := cur
	applyRepoOverrideCorePatch(&next, patch)
	applyRepoOverrideBatchPatch(&next, patch)
	return next
}

// PatchGlobalPolicy fetches the current GlobalPolicy, applies non-nil fields from patch,
// and saves with automatic CAS retry on HTTP 409 version conflicts.
func (c *Client) PatchGlobalPolicy(ctx context.Context, patch PolicyPatch) (generated.GlobalPolicy, error) {
	for attempt := range 3 {
		cur, err := c.GetGlobalPolicy(ctx)
		if err != nil {
			return generated.GlobalPolicy{}, err
		}
		next := ApplyGlobalPolicyPatch(cur, patch)
		saved, err := c.UpdateGlobalPolicy(ctx, next)
		if err == nil {
			return saved, nil
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict && attempt < 2 {
			continue
		}
		return generated.GlobalPolicy{}, err
	}
	return generated.GlobalPolicy{}, fmt.Errorf("policy update conflict after retries")
}

func applyGlobalPolicyCorePatch(cur *generated.GlobalPolicy, patch PolicyPatch) {
	if patch.Enabled != nil {
		cur.Enabled = *patch.Enabled
	}
	if patch.DryRun != nil {
		cur.DryRun = *patch.DryRun
	}
	if patch.EnrollmentMode != nil {
		cur.EnrollmentMode = generated.EnrollmentMode(*patch.EnrollmentMode)
	}
	if patch.MergeMethod != nil {
		cur.MergeMethod = generated.GlobalPolicyMergeMethod(*patch.MergeMethod)
	}
	if patch.UpdateStyle != nil {
		cur.UpdateStyle = generated.GlobalPolicyUpdateStyle(*patch.UpdateStyle)
	}
	if patch.DeleteBranchAfterMerge != nil {
		cur.DeleteBranchAfterMerge = generated.GlobalPolicyDeleteBranchAfterMerge(*patch.DeleteBranchAfterMerge)
	}
	if patch.OnActivePush != nil {
		cur.OnActivePush = generated.GlobalPolicyOnActivePush(*patch.OnActivePush)
	}
	if patch.CancelSupersededMainCI != nil {
		cur.CancelSupersededMainCi = *patch.CancelSupersededMainCI
	}
	if patch.CancelQueuedPRCI != nil {
		v := *patch.CancelQueuedPRCI
		cur.CancelQueuedPrCi = &v
	}
	copyPtr(&cur.PrCommandsEnabled, patch.PRCommandsEnabled)
	copyPtr(&cur.RequireApprovalsBeforeEnqueue, patch.RequireApprovalsBeforeEnqueue)
	copyPtr(&cur.AutoReadySkipFailedCi, patch.AutoReadySkipFailedCI)
	copyPtr(&cur.PreemptOnUrgent, patch.PreemptOnUrgent)
	copyFreezeWindowsPtr(&cur.FreezeWindows, patch.FreezeWindows)
	copyIntMapPtr(&cur.AuthorPriorityWeights, patch.AuthorPriorityWeights)
	copySlicePtr(&cur.BotAuthors, patch.BotAuthors)
	copyPtr(&cur.CiQueueWaitTimeoutMin, patch.CIQueueWaitTimeoutMin)
	copyPtr(&cur.CiEarlyFailFast, patch.CIEarlyFailFast)
	copyPtr(&cur.CiFlakyRetryMax, patch.CIFlakyRetryMax)
	copyPtr(&cur.CiFlakyRetryMaxFailedJobs, patch.CIFlakyRetryMaxFailedJobs)
	copySlicePtr(&cur.CiFlakyRetryJobPatterns, patch.CIFlakyRetryJobPatterns)
}

func applyGlobalPolicyBatchPatch(cur *generated.GlobalPolicy, patch PolicyPatch) {
	if patch.BatchEnabled != nil {
		v := *patch.BatchEnabled
		cur.BatchEnabled = &v
	}
	if patch.BatchMaxSize != nil {
		v := *patch.BatchMaxSize
		cur.BatchMaxSize = &v
	}
	if patch.BatchMinWaitSec != nil {
		v := *patch.BatchMinWaitSec
		cur.BatchMinWaitSec = &v
	}
	if patch.BatchFallbackStrategy != nil {
		v := generated.GlobalPolicyBatchFallbackStrategy(*patch.BatchFallbackStrategy)
		cur.BatchFallbackStrategy = &v
	}
	if patch.BatchCommitStyle != nil {
		v := generated.GlobalPolicyBatchCommitStyle(*patch.BatchCommitStyle)
		cur.BatchCommitStyle = &v
	}
	if patch.SpeculativeDepth != nil {
		v := *patch.SpeculativeDepth
		cur.SpeculativeDepth = &v
	}
	copyPtr(&cur.RunnerBackpressureEnabled, patch.RunnerBackpressureEnabled)
	copyPtr(&cur.RunnerBackpressureWaitingThreshold, patch.RunnerBackpressureWaitingThreshold)
	mergeNamingTemplatesDTO(&cur.Naming, patch.Naming)
	if patch.RepoAllowlist != nil {
		cur.RepoAllowlist = append([]string(nil), (*patch.RepoAllowlist)...)
	}
	if patch.RepoDenylist != nil {
		cur.RepoDenylist = append([]string(nil), (*patch.RepoDenylist)...)
	}
}

// PatchRepoOverride merges non-nil fields onto any existing repository override and persists via PUT.
func (c *Client) PatchRepoOverride(ctx context.Context, owner, repo string, patch RepoOverridePatch) (generated.RepoOverride, error) {
	fullName := owner + "/" + repo
	cur := generated.RepoOverride{RepoFullName: fullName}
	if list, err := c.ListRepoOverrides(ctx); err == nil {
		for _, item := range list.Overrides {
			if strings.EqualFold(item.RepoFullName, fullName) {
				cur = item
				break
			}
		}
	}
	cur.RepoFullName = fullName
	applyRepoOverrideCorePatch(&cur, patch)
	applyRepoOverrideBatchPatch(&cur, patch)
	return c.UpsertRepoOverride(ctx, owner, repo, cur)
}

func copyPtr[T any](dst **T, src *T) {
	if src == nil {
		return
	}
	v := *src
	*dst = &v
}

func copySlicePtr(dst **[]string, src *[]string) {
	if src == nil {
		return
	}
	cp := append([]string(nil), (*src)...)
	*dst = &cp
}

func copyFreezeWindowsPtr(dst **[]generated.FreezeWindow, src *[]generated.FreezeWindow) {
	if src == nil {
		return
	}
	cp := append([]generated.FreezeWindow(nil), (*src)...)
	*dst = &cp
}

func copyLanesPtr(dst **[]generated.QueueLane, src *[]generated.QueueLane) {
	if src == nil {
		return
	}
	cp := make([]generated.QueueLane, len(*src))
	for i, lane := range *src {
		cp[i] = generated.QueueLane{
			Name:  lane.Name,
			Paths: append([]string(nil), lane.Paths...),
		}
	}
	*dst = &cp
}

func copyIntMapPtr(dst **map[string]int, src *map[string]int) {
	if src == nil {
		return
	}
	cp := make(map[string]int, len(*src))
	for k, v := range *src {
		cp[k] = v
	}
	*dst = &cp
}

func applyRepoOverrideCorePatch(cur *generated.RepoOverride, patch RepoOverridePatch) {
	if patch.Paused != nil {
		cur.Paused = *patch.Paused
	}
	copyPtr(&cur.DryRun, patch.DryRun)
	copyPtr(&cur.EnrollmentMode, patch.EnrollmentMode)
	copyPtr(&cur.MergeMethod, patch.MergeMethod)
	copyPtr(&cur.UpdateStyle, patch.UpdateStyle)
	copyPtr(&cur.DeleteBranchAfterMerge, patch.DeleteBranchAfterMerge)
	copyPtr(&cur.RequiredChecksMode, patch.RequiredChecksMode)
	copySlicePtr(&cur.ExplicitRequiredChecks, patch.ExplicitRequiredChecks)
	copyPtr(&cur.OnActivePush, patch.OnActivePush)
	copyPtr(&cur.CiTimeoutMin, patch.CITimeoutMin)
	copyPtr(&cur.CiQueueWaitTimeoutMin, patch.CIQueueWaitTimeoutMin)
	copyPtr(&cur.CiEarlyFailFast, patch.CIEarlyFailFast)
	copyPtr(&cur.CiFlakyRetryMax, patch.CIFlakyRetryMax)
	copyPtr(&cur.CiFlakyRetryMaxFailedJobs, patch.CIFlakyRetryMaxFailedJobs)
	copySlicePtr(&cur.CiFlakyRetryJobPatterns, patch.CIFlakyRetryJobPatterns)
	copyPtr(&cur.CancelSupersededMainCi, patch.CancelSupersededMainCI)
	copyPtr(&cur.CancelQueuedPrCi, patch.CancelQueuedPRCI)
	copyPtr(&cur.PrCommandsEnabled, patch.PRCommandsEnabled)
	copyPtr(&cur.RequireApprovalsBeforeEnqueue, patch.RequireApprovalsBeforeEnqueue)
	copyPtr(&cur.AutoReadySkipFailedCi, patch.AutoReadySkipFailedCI)
	copyPtr(&cur.PreemptOnUrgent, patch.PreemptOnUrgent)
	copyFreezeWindowsPtr(&cur.FreezeWindows, patch.FreezeWindows)
	copyLanesPtr(&cur.Lanes, patch.Lanes)
	copyIntMapPtr(&cur.AuthorPriorityWeights, patch.AuthorPriorityWeights)
	copySlicePtr(&cur.BotAuthors, patch.BotAuthors)
	copySlicePtr(&cur.SupersededMainWorkflows, patch.SupersededMainWorkflows)
}

func applyRepoOverrideBatchPatch(cur *generated.RepoOverride, patch RepoOverridePatch) {
	copyPtr(&cur.BatchEnabled, patch.BatchEnabled)
	copyPtr(&cur.BatchMaxSize, patch.BatchMaxSize)
	copyPtr(&cur.BatchMinWaitSec, patch.BatchMinWaitSec)
	copyPtr(&cur.BatchFallbackStrategy, patch.BatchFallbackStrategy)
	copyPtr(&cur.BatchCommitStyle, patch.BatchCommitStyle)
	copyPtr(&cur.SpeculativeDepth, patch.SpeculativeDepth)
	copyPtr(&cur.RunnerBackpressureEnabled, patch.RunnerBackpressureEnabled)
	copyPtr(&cur.RunnerBackpressureWaitingThreshold, patch.RunnerBackpressureWaitingThreshold)
	mergeNamingTemplatesDTO(&cur.Naming, patch.Naming)
}
