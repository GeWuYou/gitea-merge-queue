package scheduler

import (
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

func deriveCandidateKind(opts candidateOpts, memberCount int) domain.CandidateKind {
	if opts.CandidateKind != "" {
		return opts.CandidateKind
	}
	if opts.TrainPosition > 0 {
		return domain.CandidateKindTrain
	}
	if opts.Single || memberCount <= 1 {
		return domain.CandidateKindSingle
	}
	return domain.CandidateKindBatch
}

func buildCandidateCommitMessageFunc(
	eff domain.EffectivePolicy,
	batchID string,
	kind domain.CandidateKind,
	baseBranch string,
) func(gitops.BatchPRInput, string) (string, string) {
	return func(it gitops.BatchPRInput, commitStyle string) (string, string) {
		targetBase := strings.TrimSpace(it.BaseBranch)
		if targetBase == "" {
			targetBase = baseBranch
		}
		renderCtx := domain.NamingRenderContext{
			CandidateID: batchID,
			Kind:        kind,
			BaseBranch:  targetBase,
			PRNumber:    it.PRNumber,
			Title:       it.Title,
			HeadBranch:  it.HeadBranch,
		}
		titleSlot := domain.SlotMergeCommitTitle
		bodySlot := domain.SlotMergeCommitBody
		if strings.EqualFold(strings.TrimSpace(commitStyle), "squash") {
			titleSlot = domain.SlotSquashCommitTitle
			bodySlot = domain.SlotSquashCommitBody
		}
		title, _ := domain.RenderNamingTemplate(titleSlot, eff.EffectiveNaming(titleSlot), renderCtx)
		body, _ := domain.RenderNamingTemplate(bodySlot, eff.EffectiveNaming(bodySlot), renderCtx)
		return title, body
	}
}

func buildCandidatePRTitleAndBody(
	eff domain.EffectivePolicy,
	batchRow domain.QueueBatch,
	kind domain.CandidateKind,
	baseBranch, baseSHA string,
	included []gitops.BuiltMember,
	candByPR map[int]domain.QueueItem,
) (string, string) {
	members := make([]domain.CandidateBodyMember, 0, len(included))
	firstTitle := ""
	for i, inc := range included {
		title := ""
		if it, ok := candByPR[inc.PRNumber]; ok {
			title = it.Title
		}
		if i == 0 {
			firstTitle = title
		}
		members = append(members, domain.CandidateBodyMember{
			PRNumber: inc.PRNumber,
			Title:    title,
			HeadSHA:  inc.HeadSHA,
		})
	}
	prTitle, _ := domain.RenderNamingTemplate(
		domain.SlotCandidatePRTitle,
		eff.EffectiveNaming(domain.SlotCandidatePRTitle),
		domain.NamingRenderContext{
			CandidateID: batchRow.ID,
			Kind:        kind,
			BaseBranch:  baseBranch,
			MemberPRs:   batchRow.MemberPRs,
			FirstTitle:  firstTitle,
		},
	)
	prBody := domain.RenderCandidateBody(domain.CandidateBodyInput{
		CandidateID: batchRow.ID,
		Kind:        kind,
		BaseBranch:  baseBranch,
		BaseSHA:     baseSHA,
		Members:     members,
	})
	return prTitle, prBody
}

func buildSerialMergeOptions(
	eff domain.EffectivePolicy,
	mergeMethod string,
	deleteBranch bool,
	item domain.QueueItem,
	pr forge.PullRequest,
) forge.MergeOptions {
	opts := forge.MergeOptions{
		Method:                 mergeMethod,
		HeadCommitID:           item.HeadSHA,
		DeleteBranchAfterMerge: deleteBranch,
	}
	var titleSlot, bodySlot domain.NamingSlot
	switch strings.ToLower(strings.TrimSpace(mergeMethod)) {
	case "squash":
		titleSlot = domain.SlotSquashCommitTitle
		bodySlot = domain.SlotSquashCommitBody
	case "merge", "rebase-merge":
		titleSlot = domain.SlotMergeCommitTitle
		bodySlot = domain.SlotMergeCommitBody
	default:
		// rebase and fast-forward-only do not synthesize a merge commit message.
		return opts
	}

	title := strings.TrimSpace(pr.Title)
	if title == "" {
		title = item.Title
	}
	headBranch := strings.TrimSpace(pr.HeadBranch)
	if headBranch == "" {
		headBranch = item.HeadBranch
	}
	baseBranch := strings.TrimSpace(pr.BaseBranch)
	if baseBranch == "" {
		baseBranch = item.BaseBranch
	}
	renderCtx := domain.NamingRenderContext{
		AttemptID:  item.ID,
		Kind:       domain.CandidateKindSingle,
		BaseBranch: baseBranch,
		PRNumber:   item.PRNumber,
		Title:      title,
		HeadBranch: headBranch,
	}
	opts.Title, _ = domain.RenderNamingTemplate(titleSlot, eff.EffectiveNaming(titleSlot), renderCtx)
	opts.Message, _ = domain.RenderNamingTemplate(bodySlot, eff.EffectiveNaming(bodySlot), renderCtx)
	return opts
}
