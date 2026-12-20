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
	Enabled                *bool
	DryRun                 *bool
	EnrollmentMode         *string
	MergeMethod            *string
	UpdateStyle            *string
	DeleteBranchAfterMerge *string
	OnActivePush           *string
	CancelSupersededMainCI *bool
	CancelQueuedPRCI       *bool
	BatchEnabled           *bool
	BatchMaxSize           *int
	BatchMinWaitSec        *int
	BatchFallbackStrategy  *string
	BatchCommitStyle       *string
	SpeculativeDepth       *int
	Naming                 *generated.NamingTemplates
	RepoAllowlist          *[]string
	RepoDenylist           *[]string
}

// RepoOverridePatch describes partial updates applied to a repository policy override.
type RepoOverridePatch struct {
	Paused                  *bool
	DryRun                  *bool
	EnrollmentMode          *string
	MergeMethod             *string
	UpdateStyle             *string
	DeleteBranchAfterMerge  *string
	RequiredChecksMode      *string
	ExplicitRequiredChecks  *[]string
	OnActivePush            *string
	CITimeoutMin            *int
	CancelSupersededMainCI  *bool
	CancelQueuedPRCI        *bool
	SupersededMainWorkflows *[]string
	BatchEnabled            *bool
	BatchMaxSize            *int
	BatchMinWaitSec         *int
	BatchFallbackStrategy   *string
	BatchCommitStyle        *string
	SpeculativeDepth        *int
	Naming                  *generated.NamingTemplates
}

// PatchGlobalPolicy fetches the current GlobalPolicy, applies non-nil fields from patch,
// and saves with automatic CAS retry on HTTP 409 version conflicts.
func (c *Client) PatchGlobalPolicy(ctx context.Context, patch PolicyPatch) (generated.GlobalPolicy, error) {
	for attempt := range 3 {
		cur, err := c.GetGlobalPolicy(ctx)
		if err != nil {
			return generated.GlobalPolicy{}, err
		}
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
		mergeNamingTemplatesDTO(&cur.Naming, patch.Naming)
		if patch.RepoAllowlist != nil {
			cur.RepoAllowlist = append([]string(nil), (*patch.RepoAllowlist)...)
		}
		if patch.RepoDenylist != nil {
			cur.RepoDenylist = append([]string(nil), (*patch.RepoDenylist)...)
		}
		saved, err := c.UpdateGlobalPolicy(ctx, cur)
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
	if patch.Paused != nil {
		cur.Paused = *patch.Paused
	}
	if patch.DryRun != nil {
		v := *patch.DryRun
		cur.DryRun = &v
	}
	if patch.EnrollmentMode != nil {
		v := *patch.EnrollmentMode
		cur.EnrollmentMode = &v
	}
	if patch.MergeMethod != nil {
		v := *patch.MergeMethod
		cur.MergeMethod = &v
	}
	if patch.UpdateStyle != nil {
		v := *patch.UpdateStyle
		cur.UpdateStyle = &v
	}
	if patch.DeleteBranchAfterMerge != nil {
		v := *patch.DeleteBranchAfterMerge
		cur.DeleteBranchAfterMerge = &v
	}
	if patch.RequiredChecksMode != nil {
		v := *patch.RequiredChecksMode
		cur.RequiredChecksMode = &v
	}
	if patch.ExplicitRequiredChecks != nil {
		cp := append([]string(nil), (*patch.ExplicitRequiredChecks)...)
		cur.ExplicitRequiredChecks = &cp
	}
	if patch.OnActivePush != nil {
		v := *patch.OnActivePush
		cur.OnActivePush = &v
	}
	if patch.CITimeoutMin != nil {
		v := *patch.CITimeoutMin
		cur.CiTimeoutMin = &v
	}
	if patch.CancelSupersededMainCI != nil {
		v := *patch.CancelSupersededMainCI
		cur.CancelSupersededMainCi = &v
	}
	if patch.CancelQueuedPRCI != nil {
		v := *patch.CancelQueuedPRCI
		cur.CancelQueuedPrCi = &v
	}
	if patch.SupersededMainWorkflows != nil {
		cp := append([]string(nil), (*patch.SupersededMainWorkflows)...)
		cur.SupersededMainWorkflows = &cp
	}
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
		v := *patch.BatchFallbackStrategy
		cur.BatchFallbackStrategy = &v
	}
	if patch.BatchCommitStyle != nil {
		v := *patch.BatchCommitStyle
		cur.BatchCommitStyle = &v
	}
	if patch.SpeculativeDepth != nil {
		v := *patch.SpeculativeDepth
		cur.SpeculativeDepth = &v
	}
	mergeNamingTemplatesDTO(&cur.Naming, patch.Naming)
	return c.UpsertRepoOverride(ctx, owner, repo, cur)
}
