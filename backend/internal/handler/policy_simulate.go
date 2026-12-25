package handler

import (
	"context"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
)

// SimulatePolicy runs a strictly read-only dry-run simulation of effective 4-layer policy,
// PR eligibility, dependency cycles, freeze status, and batch grouping preview.
func (s *Server) SimulatePolicy(ctx context.Context, request generated.SimulatePolicyRequestObject) (generated.SimulatePolicyResponseObject, error) {
	ctx = requestContext(ctx)
	if request.Body == nil {
		return generated.SimulatePolicy400JSONResponse(buildErrorResponse(ctx, "invalid_request", "request body is required")), nil
	}
	owner, repoName, ok := splitValidRepo(request.Body.Repo)
	if !ok {
		return generated.SimulatePolicy400JSONResponse(buildErrorResponse(ctx, "invalid_request", "repo must be formatted as owner/repo")), nil
	}
	fullName := owner + "/" + repoName
	if _, err := s.authorizeRepo(ctx, auth.CapPoliciesRead, fullName); err != nil {
		if isErr(err, domain.ErrForbidden) {
			return generated.SimulatePolicy403JSONResponse(buildErrorResponse(ctx, "forbidden", err.Error())), nil
		}
		return nil, err
	}

	baseBranch := ""
	if request.Body.BaseBranch != nil {
		baseBranch = strings.TrimSpace(*request.Body.BaseBranch)
	}
	var draft *domain.RepoOverride
	if request.Body.DraftOverride != nil {
		ov := fromRepoOverrideDTO(fullName, *request.Body.DraftOverride)
		draft = &ov
	}

	res, err := s.engine.SimulatePolicy(ctx, owner, repoName, baseBranch, draft)
	if err != nil {
		if isErr(err, domain.ErrInvalidPolicy) {
			httpresponse.RecordRejection(ctx, "invalid_policy", err)
			return generated.SimulatePolicy400JSONResponse(buildErrorResponse(ctx, "invalid_policy", err.Error())), nil
		}
		return nil, err
	}
	return generated.SimulatePolicy200JSONResponse(toPolicySimulationDTO(res)), nil
}

func splitValidRepo(raw string) (string, string, bool) {
	trimmed := strings.TrimSpace(raw)
	owner, repo, ok := strings.Cut(trimmed, "/")
	if !ok {
		return "", "", false
	}
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if owner == "" || repo == "" || strings.Contains(repo, "/") || strings.ContainsAny(owner+repo, " \t\r\n") {
		return "", "", false
	}
	return owner, repo, true
}

func toPolicySimulationDTO(res domain.PolicySimulationResult) generated.PolicySimulationResponse {
	prov := make([]generated.PolicyFieldProvenance, 0, len(res.Provenance))
	for _, p := range res.Provenance {
		prov = append(prov, generated.PolicyFieldProvenance{
			Field:  p.Field,
			Value:  p.Value,
			Source: generated.PolicyFieldProvenanceSource(p.Source),
		})
	}
	eligible := make([]generated.PolicySimulationPR, 0, len(res.EligiblePRs))
	for _, pr := range res.EligiblePRs {
		eligible = append(eligible, toPolicySimulationPRDTO(pr))
	}
	rejected := make([]generated.PolicySimulationPR, 0, len(res.RejectedPRs))
	for _, pr := range res.RejectedPRs {
		rejected = append(rejected, toPolicySimulationPRDTO(pr))
	}
	batches := make([]generated.PolicySimulationBatch, 0, len(res.BatchPreview))
	for _, b := range res.BatchPreview {
		members := append([]int(nil), b.MemberPRs...)
		if members == nil {
			members = []int{}
		}
		batches = append(batches, generated.PolicySimulationBatch{
			BaseBranch:    b.BaseBranch,
			CandidateKind: generated.PolicySimulationBatchCandidateKind(b.CandidateKind),
			MemberPrs:     members,
		})
	}
	return generated.PolicySimulationResponse{
		RepoFullName:     res.RepoFullName,
		BaseBranch:       res.BaseBranch,
		EffectivePolicy:  toGlobalPolicyDTO(res.EffectivePolicy.GlobalPolicy),
		Provenance:       prov,
		OpenPrsEvaluated: res.OpenPRsEvaluated,
		EligiblePrs:      eligible,
		RejectedPrs:      rejected,
		BatchPreview:     batches,
		FreezeActive:     res.FreezeActive,
		FreezeWindowName: strPtrOrNil(res.FreezeWindowName),
	}
}

func toPolicySimulationPRDTO(pr domain.PolicySimulationPR) generated.PolicySimulationPR {
	var deps *[]int
	if len(pr.DependsOn) > 0 {
		cp := append([]int(nil), pr.DependsOn...)
		deps = &cp
	}
	var cycle *bool
	if pr.CycleDetected {
		cycle = boolPtr(true)
	}
	var urgent *bool
	if pr.Urgent {
		urgent = boolPtr(true)
	}
	return generated.PolicySimulationPR{
		PrNumber:       pr.PRNumber,
		Title:          pr.Title,
		Author:         pr.Author,
		BaseBranch:     pr.BaseBranch,
		Eligible:       pr.Eligible,
		Reason:         strPtrOrNil(pr.Reason),
		PriorityWeight: pr.PriorityWeight,
		PriorityLabel:  strPtrOrNil(pr.PriorityLabel),
		DependsOn:      deps,
		CycleDetected:  cycle,
		Urgent:         urgent,
	}
}
