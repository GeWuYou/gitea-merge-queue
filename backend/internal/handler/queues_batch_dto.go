package handler

import (
	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/domain"
)

func (s *Server) toActiveBatchViewDTO(b domain.QueueBatch, ciTimeoutMin int) generated.ActiveBatchView {
	members := append([]int(nil), b.MemberPRs...)
	if members == nil {
		members = []int{}
	}
	var candidateKind *generated.ActiveBatchViewCandidateKind
	if b.CandidateKind != "" {
		ck := generated.ActiveBatchViewCandidateKind(b.CandidateKind)
		candidateKind = &ck
	}
	var bisectDepth *int
	if b.BisectDepth > 0 || b.BisectParentID != "" {
		bisectDepth = intPtr(b.BisectDepth)
	}
	return generated.ActiveBatchView{
		ID:                  b.ID,
		RepoFullName:        b.RepoFullName,
		BaseBranch:          b.BaseBranch,
		Lane:                strPtrOrNil(b.Lane),
		BaseSha:             strPtrOrNil(b.BaseSHA),
		ParentBatchID:       strPtrOrNil(b.ParentBatchID),
		TrainPosition:       intPtr(b.TrainPosition),
		CandidateKind:       candidateKind,
		BisectParentID:      strPtrOrNil(b.BisectParentID),
		BisectSide:          strPtrOrNil(b.BisectSide),
		BisectDepth:         bisectDepth,
		BatchBranch:         b.BatchBranch,
		BatchPrNumber:       b.BatchPRNumber,
		BatchPrURL:          strPtrOrNil(s.rewritePublicURL(b.BatchPRURL)),
		BatchHeadSha:        b.BatchHeadSHA,
		State:               generated.ActiveBatchViewState(b.State),
		MemberPrs:           members,
		LastCiSummary:       strPtrOrNil(b.LastCISummary),
		LastCiSummaryKey:    strPtrOrNil(b.LastCISummaryKey),
		LastCiSummaryParams: localizedParamsPtr(b.LastCISummaryParams),
		LastCiURL:           strPtrOrNil(s.rewritePublicURL(b.LastCIURL)),
		CiTimeoutMin:        intPtr(ciTimeoutMin),
		CreatedAt:           b.CreatedAt,
		StateEnteredAt:      b.StateEnteredAt,
	}
}
