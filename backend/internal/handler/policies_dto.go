package handler

import (
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/domain"
)

func toGlobalPolicyDTO(p domain.GlobalPolicy) generated.GlobalPolicy {
	explicit := append([]string(nil), p.ExplicitRequiredChecks...)
	allow := nonNilStringSlice(p.RepoAllowlist)
	deny := nonNilStringSlice(p.RepoDenylist)
	wfs := nonNilStringSlice(p.SupersededMainWorkflow)
	holds := nonNilStringSlice(p.HoldLabels)
	flakyPatterns := nonNilStringSlice(p.CIFlakyRetryJobPatterns)
	botAuthors := nonNilStringSlice(p.BotAuthors)
	weights := cloneIntMapOrEmpty(p.PriorityWeights)
	authorWeights := cloneIntMapOrEmpty(p.AuthorPriorityWeights)
	fallback := generated.GlobalPolicyBatchFallbackStrategy(p.EffectiveBatchFallbackStrategy())
	commitStyle := generated.GlobalPolicyBatchCommitStyle(p.EffectiveBatchCommitStyle())
	return generated.GlobalPolicy{
		Version:                            p.Version,
		Enabled:                            p.Enabled,
		DryRun:                             p.DryRun,
		EnrollmentMode:                     generated.EnrollmentMode(p.EffectiveEnrollmentMode()),
		MergeMethod:                        generated.GlobalPolicyMergeMethod(p.MergeMethod),
		UpdateStyle:                        generated.GlobalPolicyUpdateStyle(p.UpdateStyle),
		DeleteBranchAfterMerge:             generated.GlobalPolicyDeleteBranchAfterMerge(p.DeleteBranchAfterMerge),
		RequiredChecksMode:                 generated.GlobalPolicyRequiredChecksMode(p.RequiredChecksMode),
		ExplicitRequiredChecks:             &explicit,
		OnActivePush:                       generated.GlobalPolicyOnActivePush(p.OnActivePush),
		MaxActivePushRetries:               p.MaxActivePushRetries,
		CiAppearTimeoutSec:                 p.CIAppearTimeoutSec,
		CiTimeoutMin:                       p.CITimeoutMin,
		CiQueueWaitTimeoutMin:              intPtr(p.CIQueueWaitTimeoutMin),
		CiEarlyFailFast:                    boolPtr(p.CIEarlyFailFast),
		CiFlakyRetryMax:                    intPtr(p.CIFlakyRetryMax),
		CiFlakyRetryMaxFailedJobs:          intPtr(p.EffectiveCIFlakyRetryMaxFailedJobs()),
		CiFlakyRetryJobPatterns:            &flakyPatterns,
		ReconcileActiveSec:                 p.ReconcileActiveSec,
		ReconcileIdleSec:                   p.ReconcileIdleSec,
		CancelSupersededMainCi:             p.CancelSupersededMainCI,
		CancelQueuedPrCi:                   boolPtr(p.CancelQueuedPRCI),
		PrStatusCommentEnabled:             boolPtr(p.PRStatusCommentEnabled),
		PrCommandsEnabled:                  boolPtr(p.PRCommandsEnabled),
		RequireApprovalsBeforeEnqueue:      boolPtr(p.RequireApprovalsBeforeEnqueue),
		AutoReadySkipFailedCi:              boolPtr(p.AutoReadySkipFailedCI),
		PreemptOnUrgent:                    boolPtr(p.PreemptOnUrgent),
		FreezeWindows:                      toFreezeWindowsDTO(p.FreezeWindows),
		SupersededMainWorkflows:            wfs,
		BatchEnabled:                       boolPtr(p.BatchEnabled),
		BatchMaxSize:                       intPtr(p.EffectiveBatchMaxSize()),
		BatchMinWaitSec:                    intPtr(p.BatchMinWaitSec),
		BatchFallbackStrategy:              &fallback,
		BatchCommitStyle:                   &commitStyle,
		SpeculativeDepth:                   intPtr(p.EffectiveSpeculativeDepth()),
		RunnerBackpressureEnabled:          boolPtr(p.RunnerBackpressureEnabled),
		RunnerBackpressureWaitingThreshold: intPtr(p.EffectiveRunnerBackpressureWaitingThreshold()),
		Naming:                             toNamingTemplatesDTO(p.Naming),
		Labels: generated.LabelConfig{
			Queue:  p.Labels.Queue,
			Failed: p.Labels.Failed,
			Paused: strPtrOrNil(p.Labels.Paused),
		},
		HoldLabels:            holds,
		PriorityWeights:       weights,
		AuthorPriorityWeights: &authorWeights,
		BotAuthors:            &botAuthors,
		RepoAllowlist:         allow,
		RepoDenylist:          deny,
	}
}

func fromGlobalPolicyDTO(dto generated.GlobalPolicy) domain.GlobalPolicy {
	var explicit []string
	if dto.ExplicitRequiredChecks != nil {
		explicit = append([]string(nil), (*dto.ExplicitRequiredChecks)...)
	}
	paused := ""
	if dto.Labels.Paused != nil {
		paused = *dto.Labels.Paused
	}
	weights := cloneIntMapOrEmpty(dto.PriorityWeights)
	authorWeights := map[string]int{}
	if dto.AuthorPriorityWeights != nil {
		authorWeights = cloneIntMapOrEmpty(*dto.AuthorPriorityWeights)
	}
	botAuthors := []string{}
	if dto.BotAuthors != nil {
		botAuthors = append([]string(nil), (*dto.BotAuthors)...)
	}
	enrollmentMode := string(dto.EnrollmentMode)
	if enrollmentMode == "" {
		enrollmentMode = "label"
	}
	batchFallback := "bisect"
	if dto.BatchFallbackStrategy != nil && string(*dto.BatchFallbackStrategy) != "" {
		batchFallback = string(*dto.BatchFallbackStrategy)
	}
	batchStyle := "merge"
	if dto.BatchCommitStyle != nil && string(*dto.BatchCommitStyle) != "" {
		batchStyle = string(*dto.BatchCommitStyle)
	}
	var ciFlakyPatterns []string
	if dto.CiFlakyRetryJobPatterns != nil {
		ciFlakyPatterns = append([]string(nil), (*dto.CiFlakyRetryJobPatterns)...)
	}
	return domain.GlobalPolicy{
		Version:                            dto.Version,
		Enabled:                            dto.Enabled,
		DryRun:                             dto.DryRun,
		EnrollmentMode:                     enrollmentMode,
		MergeMethod:                        string(dto.MergeMethod),
		UpdateStyle:                        string(dto.UpdateStyle),
		DeleteBranchAfterMerge:             string(dto.DeleteBranchAfterMerge),
		RequiredChecksMode:                 string(dto.RequiredChecksMode),
		ExplicitRequiredChecks:             explicit,
		OnActivePush:                       string(dto.OnActivePush),
		MaxActivePushRetries:               dto.MaxActivePushRetries,
		CIAppearTimeoutSec:                 dto.CiAppearTimeoutSec,
		CITimeoutMin:                       dto.CiTimeoutMin,
		CIQueueWaitTimeoutMin:              derefInt(dto.CiQueueWaitTimeoutMin, 0),
		CIEarlyFailFast:                    derefBool(dto.CiEarlyFailFast, false),
		CIFlakyRetryMax:                    derefInt(dto.CiFlakyRetryMax, 0),
		CIFlakyRetryMaxFailedJobs:          derefInt(dto.CiFlakyRetryMaxFailedJobs, 2),
		CIFlakyRetryJobPatterns:            ciFlakyPatterns,
		ReconcileActiveSec:                 dto.ReconcileActiveSec,
		ReconcileIdleSec:                   dto.ReconcileIdleSec,
		CancelSupersededMainCI:             dto.CancelSupersededMainCi,
		CancelQueuedPRCI:                   derefBool(dto.CancelQueuedPrCi, false),
		PRStatusCommentEnabled:             derefBool(dto.PrStatusCommentEnabled, false),
		PRCommandsEnabled:                  derefBool(dto.PrCommandsEnabled, true),
		RequireApprovalsBeforeEnqueue:      derefBool(dto.RequireApprovalsBeforeEnqueue, false),
		AutoReadySkipFailedCI:              derefBool(dto.AutoReadySkipFailedCi, false),
		PreemptOnUrgent:                    derefBool(dto.PreemptOnUrgent, false),
		FreezeWindows:                      fromFreezeWindowsDTO(dto.FreezeWindows),
		SupersededMainWorkflow:             append([]string(nil), dto.SupersededMainWorkflows...),
		BatchEnabled:                       derefBool(dto.BatchEnabled, false),
		BatchMaxSize:                       derefInt(dto.BatchMaxSize, 3),
		BatchMinWaitSec:                    derefInt(dto.BatchMinWaitSec, 15),
		BatchFallbackStrategy:              batchFallback,
		BatchCommitStyle:                   batchStyle,
		SpeculativeDepth:                   derefInt(dto.SpeculativeDepth, 1),
		RunnerBackpressureEnabled:          derefBool(dto.RunnerBackpressureEnabled, false),
		RunnerBackpressureWaitingThreshold: derefInt(dto.RunnerBackpressureWaitingThreshold, 4),
		Naming:                             fromNamingTemplatesDTO(dto.Naming),
		Labels: domain.LabelConfig{
			Queue:  dto.Labels.Queue,
			Failed: dto.Labels.Failed,
			Paused: paused,
		},
		HoldLabels:            append([]string(nil), dto.HoldLabels...),
		PriorityWeights:       weights,
		AuthorPriorityWeights: authorWeights,
		BotAuthors:            botAuthors,
		RepoAllowlist:         append([]string(nil), dto.RepoAllowlist...),
		RepoDenylist:          append([]string(nil), dto.RepoDenylist...),
	}
}

func toRunnerPoolDTO(p domain.RunnerPool) generated.RunnerPool {
	patterns := nonNilStringSlice(p.RepoPatterns)
	upd := p.UpdatedAt
	return generated.RunnerPool{
		Name:         p.Name,
		MaxActive:    p.MaxActive,
		RepoPatterns: patterns,
		Enabled:      p.Enabled,
		UpdatedAt:    &upd,
	}
}

func toRepoOverrideDTO(ov domain.RepoOverride) generated.RepoOverride {
	var explicit, wfs, flakyPatterns, botAuthors *[]string
	var authorWeights *map[string]int
	if len(ov.ExplicitRequiredChecks) > 0 {
		cp := append([]string(nil), ov.ExplicitRequiredChecks...)
		explicit = &cp
	}
	if len(ov.SupersededMainWorkflow) > 0 {
		cp := append([]string(nil), ov.SupersededMainWorkflow...)
		wfs = &cp
	}
	if len(ov.CIFlakyRetryJobPatterns) > 0 {
		cp := append([]string(nil), ov.CIFlakyRetryJobPatterns...)
		flakyPatterns = &cp
	}
	if len(ov.BotAuthors) > 0 {
		cp := append([]string(nil), ov.BotAuthors...)
		botAuthors = &cp
	}
	if len(ov.AuthorPriorityWeights) > 0 {
		cp := cloneIntMapOrEmpty(ov.AuthorPriorityWeights)
		authorWeights = &cp
	}
	upd := ov.UpdatedAt
	return generated.RepoOverride{
		RepoFullName:                       ov.RepoFullName,
		Paused:                             ov.Paused,
		DryRun:                             ov.DryRun,
		EnrollmentMode:                     strPtrOrNil(ov.EnrollmentMode),
		MergeMethod:                        strPtrOrNil(ov.MergeMethod),
		UpdateStyle:                        strPtrOrNil(ov.UpdateStyle),
		DeleteBranchAfterMerge:             strPtrOrNil(ov.DeleteBranchAfterMerge),
		RequiredChecksMode:                 strPtrOrNil(ov.RequiredChecksMode),
		ExplicitRequiredChecks:             explicit,
		OnActivePush:                       strPtrOrNil(ov.OnActivePush),
		CiTimeoutMin:                       ov.CITimeoutMin,
		CiQueueWaitTimeoutMin:              ov.CIQueueWaitTimeoutMin,
		CiEarlyFailFast:                    ov.CIEarlyFailFast,
		CiFlakyRetryMax:                    ov.CIFlakyRetryMax,
		CiFlakyRetryMaxFailedJobs:          ov.CIFlakyRetryMaxFailedJobs,
		CiFlakyRetryJobPatterns:            flakyPatterns,
		CancelSupersededMainCi:             ov.CancelSupersededMainCI,
		CancelQueuedPrCi:                   ov.CancelQueuedPRCI,
		PrStatusCommentEnabled:             ov.PRStatusCommentEnabled,
		PrCommandsEnabled:                  ov.PRCommandsEnabled,
		RequireApprovalsBeforeEnqueue:      ov.RequireApprovalsBeforeEnqueue,
		AutoReadySkipFailedCi:              ov.AutoReadySkipFailedCI,
		PreemptOnUrgent:                    ov.PreemptOnUrgent,
		FreezeWindows:                      toFreezeWindowsDTO(ov.FreezeWindows),
		Lanes:                              toQueueLanesDTO(ov.Lanes),
		AuthorPriorityWeights:              authorWeights,
		BotAuthors:                         botAuthors,
		SupersededMainWorkflows:            wfs,
		BatchEnabled:                       ov.BatchEnabled,
		BatchMaxSize:                       ov.BatchMaxSize,
		BatchMinWaitSec:                    ov.BatchMinWaitSec,
		BatchFallbackStrategy:              strPtrOrNil(ov.BatchFallbackStrategy),
		BatchCommitStyle:                   strPtrOrNil(ov.BatchCommitStyle),
		SpeculativeDepth:                   ov.SpeculativeDepth,
		RunnerBackpressureEnabled:          ov.RunnerBackpressureEnabled,
		RunnerBackpressureWaitingThreshold: ov.RunnerBackpressureWaitingThreshold,
		Naming:                             toNamingTemplatesDTO(ov.Naming),
		UpdatedAt:                          &upd,
	}
}

func fromRepoOverrideDTO(fullName string, dto generated.RepoOverride) domain.RepoOverride {
	paused := dto.Paused
	ov := domain.RepoOverride{
		RepoFullName:                       fullName,
		Paused:                             paused,
		PausedOverride:                     &paused,
		DryRun:                             dto.DryRun,
		CITimeoutMin:                       dto.CiTimeoutMin,
		CIQueueWaitTimeoutMin:              dto.CiQueueWaitTimeoutMin,
		CIEarlyFailFast:                    dto.CiEarlyFailFast,
		CIFlakyRetryMax:                    dto.CiFlakyRetryMax,
		CIFlakyRetryMaxFailedJobs:          dto.CiFlakyRetryMaxFailedJobs,
		CancelSupersededMainCI:             dto.CancelSupersededMainCi,
		CancelQueuedPRCI:                   dto.CancelQueuedPrCi,
		PRStatusCommentEnabled:             dto.PrStatusCommentEnabled,
		PRCommandsEnabled:                  dto.PrCommandsEnabled,
		RequireApprovalsBeforeEnqueue:      dto.RequireApprovalsBeforeEnqueue,
		AutoReadySkipFailedCI:              dto.AutoReadySkipFailedCi,
		PreemptOnUrgent:                    dto.PreemptOnUrgent,
		FreezeWindows:                      fromFreezeWindowsDTO(dto.FreezeWindows),
		Lanes:                              fromQueueLanesDTO(dto.Lanes),
		BatchEnabled:                       dto.BatchEnabled,
		BatchMaxSize:                       dto.BatchMaxSize,
		BatchMinWaitSec:                    dto.BatchMinWaitSec,
		SpeculativeDepth:                   dto.SpeculativeDepth,
		RunnerBackpressureEnabled:          dto.RunnerBackpressureEnabled,
		RunnerBackpressureWaitingThreshold: dto.RunnerBackpressureWaitingThreshold,
	}
	if dto.BatchFallbackStrategy != nil {
		ov.BatchFallbackStrategy = *dto.BatchFallbackStrategy
	}
	if dto.BatchCommitStyle != nil {
		ov.BatchCommitStyle = *dto.BatchCommitStyle
	}
	if dto.EnrollmentMode != nil {
		ov.EnrollmentMode = *dto.EnrollmentMode
	}
	if dto.MergeMethod != nil {
		ov.MergeMethod = *dto.MergeMethod
	}
	if dto.UpdateStyle != nil {
		ov.UpdateStyle = *dto.UpdateStyle
	}
	if dto.DeleteBranchAfterMerge != nil {
		ov.DeleteBranchAfterMerge = *dto.DeleteBranchAfterMerge
	}
	if dto.RequiredChecksMode != nil {
		ov.RequiredChecksMode = *dto.RequiredChecksMode
	}
	if dto.ExplicitRequiredChecks != nil {
		ov.ExplicitRequiredChecks = append([]string(nil), (*dto.ExplicitRequiredChecks)...)
	}
	if dto.OnActivePush != nil {
		ov.OnActivePush = *dto.OnActivePush
	}
	if dto.SupersededMainWorkflows != nil {
		ov.SupersededMainWorkflow = append([]string(nil), (*dto.SupersededMainWorkflows)...)
	}
	if dto.CiFlakyRetryJobPatterns != nil {
		ov.CIFlakyRetryJobPatterns = append([]string(nil), (*dto.CiFlakyRetryJobPatterns)...)
	}
	if dto.AuthorPriorityWeights != nil {
		ov.AuthorPriorityWeights = cloneIntMapOrEmpty(*dto.AuthorPriorityWeights)
	}
	if dto.BotAuthors != nil {
		ov.BotAuthors = append([]string(nil), (*dto.BotAuthors)...)
	}
	ov.Naming = fromNamingTemplatesDTO(dto.Naming)
	return ov
}

func nonNilStringSlice(in []string) []string {
	out := append([]string(nil), in...)
	if out == nil {
		return []string{}
	}
	return out
}

func cloneIntMapOrEmpty(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func derefInt(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

func derefBool(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func toFreezeWindowsDTO(src []domain.FreezeWindow) *[]generated.FreezeWindow {
	if len(src) == 0 {
		return nil
	}
	out := make([]generated.FreezeWindow, 0, len(src))
	for _, w := range src {
		var days *[]int
		if len(w.DaysOfWeek) > 0 {
			cp := append([]int(nil), w.DaysOfWeek...)
			days = &cp
		}
		var until *time.Time
		if w.Until != nil && !w.Until.IsZero() {
			u := w.Until.UTC()
			until = &u
		}
		var allowBypass *bool
		if w.AllowUrgentBypass {
			allowBypass = boolPtr(true)
		}
		out = append(out, generated.FreezeWindow{
			Name:              w.Name,
			DaysOfWeek:        days,
			StartUtc:          strPtrOrNil(w.StartUTC),
			EndUtc:            strPtrOrNil(w.EndUTC),
			Until:             until,
			Reason:            strPtrOrNil(w.Reason),
			AllowUrgentBypass: allowBypass,
		})
	}
	return &out
}

func fromFreezeWindowsDTO(src *[]generated.FreezeWindow) []domain.FreezeWindow {
	if src == nil || len(*src) == 0 {
		return nil
	}
	out := make([]domain.FreezeWindow, 0, len(*src))
	for _, w := range *src {
		fw := domain.FreezeWindow{
			Name:              w.Name,
			AllowUrgentBypass: derefBool(w.AllowUrgentBypass, false),
		}
		if w.DaysOfWeek != nil {
			fw.DaysOfWeek = append([]int(nil), (*w.DaysOfWeek)...)
		}
		if w.StartUtc != nil {
			fw.StartUTC = *w.StartUtc
		}
		if w.EndUtc != nil {
			fw.EndUTC = *w.EndUtc
		}
		if w.Until != nil && !w.Until.IsZero() {
			u := w.Until.UTC()
			fw.Until = &u
		}
		if w.Reason != nil {
			fw.Reason = *w.Reason
		}
		out = append(out, fw)
	}
	return out
}

func toQueueLanesDTO(src []domain.QueueLane) *[]generated.QueueLane {
	if len(src) == 0 {
		return nil
	}
	out := make([]generated.QueueLane, 0, len(src))
	for _, lane := range src {
		out = append(out, generated.QueueLane{
			Name:  lane.Name,
			Paths: nonNilStringSlice(lane.Paths),
		})
	}
	return &out
}

func fromQueueLanesDTO(src *[]generated.QueueLane) []domain.QueueLane {
	if src == nil || len(*src) == 0 {
		return nil
	}
	out := make([]domain.QueueLane, 0, len(*src))
	for _, lane := range *src {
		out = append(out, domain.QueueLane{
			Name:  lane.Name,
			Paths: append([]string(nil), lane.Paths...),
		})
	}
	return out
}
