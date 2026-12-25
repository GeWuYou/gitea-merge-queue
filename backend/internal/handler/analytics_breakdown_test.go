package handler

import (
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func TestBuildAnalyticsSummaryBreakdownAndTrainsPromoted(t *testing.T) {
	events := []domain.AuditEvent{
		{Kind: string(domain.QueueEventEnqueued)},
		{Kind: string(domain.QueueEventMerged)},
		{Kind: string(domain.QueueEventTrainPromoted)},
		{Kind: string(domain.QueueEventTrainPromoted)},
		{Kind: string(domain.QueueEventSupersededMainCICancelled)},
		{Kind: string(domain.QueueEventQueuedPRCICancelled)},
		{Kind: string(domain.QueueEventQueuedPRCICancelled)},
		{Kind: string(domain.QueueEventQueuedPRCICancelled)},
		{Kind: string(domain.QueueEventCandidateCICancelled)},
	}

	summary := buildAnalyticsSummary(events, nil)
	if summary.CancelledMainCi != 5 {
		t.Fatalf("expected CancelledMainCi=5, got %d", summary.CancelledMainCi)
	}
	if intValPtr(summary.SpeculativeTrainsPromoted) != 2 {
		t.Fatalf("expected SpeculativeTrainsPromoted=2, got %d", intValPtr(summary.SpeculativeTrainsPromoted))
	}
	if intValPtr(summary.CancelledSupersededMainCi) != 1 {
		t.Fatalf("expected CancelledSupersededMainCi=1, got %d", intValPtr(summary.CancelledSupersededMainCi))
	}
	if intValPtr(summary.CancelledQueuedPrCi) != 3 {
		t.Fatalf("expected CancelledQueuedPrCi=3, got %d", intValPtr(summary.CancelledQueuedPrCi))
	}
	if intValPtr(summary.CancelledCandidateCi) != 1 {
		t.Fatalf("expected CancelledCandidateCi=1, got %d", intValPtr(summary.CancelledCandidateCi))
	}
}
