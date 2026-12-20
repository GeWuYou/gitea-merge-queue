package handler

import (
	"context"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/domain"
)

func (s *Server) populateBatchAnalytics(
	ctx context.Context,
	since *time.Time,
	repoFilter string,
	summary *generated.AnalyticsSummary,
) {
	batches, err := s.store.ListBatchesSince(ctx, since, repoFilter)
	if err != nil {
		return
	}
	var created, merged, fallback, aborted, prsInBatches, ciRunsSaved int
	for _, b := range batches {
		// Measure multi-PR batches consistently so 1-PR verified FF candidates or
		// 1-PR speculative slots do not asymmetrically skew batch counters.
		if len(b.MemberPRs) < 2 {
			continue
		}
		created++
		switch b.State {
		case domain.BatchMerged:
			merged++
			prsInBatches += len(b.MemberPRs)
			if len(b.MemberPRs) >= 2 {
				ciRunsSaved += len(b.MemberPRs) - 1
			}
		case domain.BatchFallback:
			fallback++
		case domain.BatchAborted:
			aborted++
		}
	}
	summary.BatchesCreated = intPtr(created)
	summary.BatchesMerged = intPtr(merged)
	summary.BatchesFallback = intPtr(fallback)
	summary.BatchesAborted = intPtr(aborted)
	summary.PrsMergedInBatches = intPtr(prsInBatches)
	summary.BatchCiRunsSaved = intPtr(ciRunsSaved)
}

func intValPtr(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
