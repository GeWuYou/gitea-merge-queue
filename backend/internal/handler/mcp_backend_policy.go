package handler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

func (b *mcpBackend) GetGlobalPolicy(ctx context.Context) (generated.GlobalPolicy, error) {
	resp, err := b.srv.GetGlobalPolicy(ctx, generated.GetGlobalPolicyRequestObject{})
	if err != nil {
		return generated.GlobalPolicy{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.GetGlobalPolicy200JSONResponse); isOK {
		return generated.GlobalPolicy(ok), nil
	}
	return generated.GlobalPolicy{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) PatchGlobalPolicy(ctx context.Context, patch railclient.PolicyPatch) (generated.GlobalPolicy, error) {
	for attempt := range 3 {
		cur, err := b.GetGlobalPolicy(ctx)
		if err != nil {
			return generated.GlobalPolicy{}, err
		}
		applyMCPGlobalPolicyCorePatch(&cur, patch)
		applyMCPGlobalPolicyBatchPatch(&cur, patch)

		body := cur
		resp, err := b.srv.UpdateGlobalPolicy(ctx, generated.UpdateGlobalPolicyRequestObject{Body: &body})
		if err != nil {
			if errors.Is(err, domain.ErrVersionConflict) && attempt < 2 {
				continue
			}
			return generated.GlobalPolicy{}, formatMCPBackendErr(err)
		}
		switch r := resp.(type) {
		case generated.UpdateGlobalPolicy200JSONResponse:
			return generated.GlobalPolicy(r), nil
		case generated.UpdateGlobalPolicy409JSONResponse:
			if attempt < 2 {
				continue
			}
			return generated.GlobalPolicy{}, fmt.Errorf("409 conflict (%s): %s", r.Code, r.Message)
		case generated.UpdateGlobalPolicy400JSONResponse:
			return generated.GlobalPolicy{}, fmt.Errorf("400 bad request (%s): %s", r.Code, r.Message)
		default:
			return generated.GlobalPolicy{}, fmt.Errorf("unexpected response type %T", resp)
		}
	}
	return generated.GlobalPolicy{}, fmt.Errorf("409 conflict: policy update conflict after retries")
}

func applyMCPGlobalPolicyCorePatch(cur *generated.GlobalPolicy, patch railclient.PolicyPatch) {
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
	copyMCPPtr(&cur.CancelQueuedPrCi, patch.CancelQueuedPRCI)
	copyMCPPtr(&cur.PrCommandsEnabled, patch.PRCommandsEnabled)
	copyMCPPtr(&cur.RequireApprovalsBeforeEnqueue, patch.RequireApprovalsBeforeEnqueue)
	copyMCPPtr(&cur.AutoReadySkipFailedCi, patch.AutoReadySkipFailedCI)
	copyMCPPtr(&cur.PreemptOnUrgent, patch.PreemptOnUrgent)
	copyMCPFreezeWindowsPtr(&cur.FreezeWindows, patch.FreezeWindows)
	copyMCPIntMapPtr(&cur.AuthorPriorityWeights, patch.AuthorPriorityWeights)
	copyMCPSlicePtr(&cur.BotAuthors, patch.BotAuthors)
	copyMCPPtr(&cur.CiQueueWaitTimeoutMin, patch.CIQueueWaitTimeoutMin)
	copyMCPPtr(&cur.CiEarlyFailFast, patch.CIEarlyFailFast)
	copyMCPPtr(&cur.CiFlakyRetryMax, patch.CIFlakyRetryMax)
	copyMCPPtr(&cur.CiFlakyRetryMaxFailedJobs, patch.CIFlakyRetryMaxFailedJobs)
	copyMCPSlicePtr(&cur.CiFlakyRetryJobPatterns, patch.CIFlakyRetryJobPatterns)
}

func applyMCPGlobalPolicyBatchPatch(cur *generated.GlobalPolicy, patch railclient.PolicyPatch) {
	copyMCPPtr(&cur.BatchEnabled, patch.BatchEnabled)
	copyMCPPtr(&cur.BatchMaxSize, patch.BatchMaxSize)
	copyMCPPtr(&cur.BatchMinWaitSec, patch.BatchMinWaitSec)
	if patch.BatchFallbackStrategy != nil {
		v := generated.GlobalPolicyBatchFallbackStrategy(*patch.BatchFallbackStrategy)
		cur.BatchFallbackStrategy = &v
	}
	if patch.BatchCommitStyle != nil {
		v := generated.GlobalPolicyBatchCommitStyle(*patch.BatchCommitStyle)
		cur.BatchCommitStyle = &v
	}
	applyNamingTemplatesPatch(&cur.Naming, patch.Naming)
	if patch.RepoAllowlist != nil {
		cur.RepoAllowlist = append([]string(nil), (*patch.RepoAllowlist)...)
	}
	if patch.RepoDenylist != nil {
		cur.RepoDenylist = append([]string(nil), (*patch.RepoDenylist)...)
	}
}

func (b *mcpBackend) ListRepoOverrides(ctx context.Context) (generated.RepoOverrideListResponse, error) {
	resp, err := b.srv.ListRepoOverrides(ctx, generated.ListRepoOverridesRequestObject{})
	if err != nil {
		return generated.RepoOverrideListResponse{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.ListRepoOverrides200JSONResponse); isOK {
		return generated.RepoOverrideListResponse(ok), nil
	}
	return generated.RepoOverrideListResponse{}, fmt.Errorf("unexpected response type %T", resp)
}

func (b *mcpBackend) PatchRepoOverride(ctx context.Context, owner, repo string, patch railclient.RepoOverridePatch) (generated.RepoOverride, error) {
	fullName := owner + "/" + repo
	cur := generated.RepoOverride{RepoFullName: fullName}
	if list, err := b.ListRepoOverrides(ctx); err == nil {
		for _, item := range list.Overrides {
			if strings.EqualFold(item.RepoFullName, fullName) {
				cur = item
				break
			}
		}
	}
	cur.RepoFullName = fullName
	applyMCPRepoOverridePatch(&cur, patch)

	body := cur
	resp, err := b.srv.UpsertRepoOverride(ctx, generated.UpsertRepoOverrideRequestObject{
		Owner: owner,
		Repo:  repo,
		Body:  &body,
	})
	if err != nil {
		return generated.RepoOverride{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.UpsertRepoOverride200JSONResponse); isOK {
		return generated.RepoOverride(ok), nil
	}
	return generated.RepoOverride{}, fmt.Errorf("unexpected response type %T", resp)
}

func applyMCPRepoOverridePatch(cur *generated.RepoOverride, patch railclient.RepoOverridePatch) {
	if patch.Paused != nil {
		cur.Paused = *patch.Paused
	}
	copyMCPPtr(&cur.DryRun, patch.DryRun)
	copyMCPPtr(&cur.EnrollmentMode, patch.EnrollmentMode)
	copyMCPPtr(&cur.MergeMethod, patch.MergeMethod)
	copyMCPPtr(&cur.UpdateStyle, patch.UpdateStyle)
	copyMCPPtr(&cur.DeleteBranchAfterMerge, patch.DeleteBranchAfterMerge)
	copyMCPPtr(&cur.RequiredChecksMode, patch.RequiredChecksMode)
	copyMCPSlicePtr(&cur.ExplicitRequiredChecks, patch.ExplicitRequiredChecks)
	copyMCPPtr(&cur.OnActivePush, patch.OnActivePush)
	copyMCPPtr(&cur.CiTimeoutMin, patch.CITimeoutMin)
	copyMCPPtr(&cur.CiQueueWaitTimeoutMin, patch.CIQueueWaitTimeoutMin)
	copyMCPPtr(&cur.CiEarlyFailFast, patch.CIEarlyFailFast)
	copyMCPPtr(&cur.CiFlakyRetryMax, patch.CIFlakyRetryMax)
	copyMCPPtr(&cur.CiFlakyRetryMaxFailedJobs, patch.CIFlakyRetryMaxFailedJobs)
	copyMCPSlicePtr(&cur.CiFlakyRetryJobPatterns, patch.CIFlakyRetryJobPatterns)
	copyMCPPtr(&cur.CancelSupersededMainCi, patch.CancelSupersededMainCI)
	copyMCPPtr(&cur.CancelQueuedPrCi, patch.CancelQueuedPRCI)
	copyMCPPtr(&cur.PrCommandsEnabled, patch.PRCommandsEnabled)
	copyMCPPtr(&cur.RequireApprovalsBeforeEnqueue, patch.RequireApprovalsBeforeEnqueue)
	copyMCPPtr(&cur.AutoReadySkipFailedCi, patch.AutoReadySkipFailedCI)
	copyMCPPtr(&cur.PreemptOnUrgent, patch.PreemptOnUrgent)
	copyMCPFreezeWindowsPtr(&cur.FreezeWindows, patch.FreezeWindows)
	copyMCPLanesPtr(&cur.Lanes, patch.Lanes)
	copyMCPIntMapPtr(&cur.AuthorPriorityWeights, patch.AuthorPriorityWeights)
	copyMCPSlicePtr(&cur.BotAuthors, patch.BotAuthors)
	copyMCPSlicePtr(&cur.SupersededMainWorkflows, patch.SupersededMainWorkflows)
	copyMCPPtr(&cur.BatchEnabled, patch.BatchEnabled)
	copyMCPPtr(&cur.BatchMaxSize, patch.BatchMaxSize)
	copyMCPPtr(&cur.BatchMinWaitSec, patch.BatchMinWaitSec)
	copyMCPPtr(&cur.BatchFallbackStrategy, patch.BatchFallbackStrategy)
	copyMCPPtr(&cur.BatchCommitStyle, patch.BatchCommitStyle)
	applyNamingTemplatesPatch(&cur.Naming, patch.Naming)
}

func copyMCPPtr[T any](dst **T, src *T) {
	if src == nil {
		return
	}
	v := *src
	*dst = &v
}

func copyMCPSlicePtr(dst **[]string, src *[]string) {
	if src == nil {
		return
	}
	cp := append([]string(nil), (*src)...)
	*dst = &cp
}

func copyMCPFreezeWindowsPtr(dst **[]generated.FreezeWindow, src *[]generated.FreezeWindow) {
	if src == nil {
		return
	}
	cp := append([]generated.FreezeWindow(nil), (*src)...)
	*dst = &cp
}

func copyMCPLanesPtr(dst **[]generated.QueueLane, src *[]generated.QueueLane) {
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

func copyMCPIntMapPtr(dst **map[string]int, src *map[string]int) {
	if src == nil {
		return
	}
	cp := make(map[string]int, len(*src))
	for k, v := range *src {
		cp[k] = v
	}
	*dst = &cp
}

func (b *mcpBackend) DeleteRepoOverride(ctx context.Context, owner, repo string) (generated.ActionResult, error) {
	resp, err := b.srv.DeleteRepoOverride(ctx, generated.DeleteRepoOverrideRequestObject{Owner: owner, Repo: repo})
	if err != nil {
		return generated.ActionResult{}, formatMCPBackendErr(err)
	}
	if ok, isOK := resp.(generated.DeleteRepoOverride200JSONResponse); isOK {
		return generated.ActionResult(ok), nil
	}
	return generated.ActionResult{}, fmt.Errorf("unexpected response type %T", resp)
}
