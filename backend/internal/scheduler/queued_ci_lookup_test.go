package scheduler

import (
	"context"
	"slices"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/store"
)

func TestPreemptionListsRunsOnceAcrossBusyBranches(t *testing.T) {
	e, ff, _, db := newTestHarness(t, domain.DefaultGlobalPolicy(), nil)
	ctx := context.Background()
	const repo = "acme/app"
	ff.addRepo(repo, "base")
	add := func(n int, branch, sha string, state domain.QueueState) {
		t.Helper()
		_, err := db.UpsertQueueItem(ctx, domain.QueueItem{RepoFullName: repo, PRNumber: n, BaseBranch: branch, HeadSHA: sha, State: state})
		if err != nil {
			t.Fatal(err)
		}
	}
	add(1, "main", "shared", domain.StateWaitingCI)
	add(2, "release", "live", domain.StateWaitingCI)
	add(3, "release", "SHARED", domain.StateQueued)
	add(4, "idle", "free", domain.StateQueued)
	e.cancelPreemptedRepoQueuedCI(ctx, "acme", "app")
	if ff.runListCalls != 0 {
		t.Fatal("no unambiguous preempted work, expected no Actions requests")
	}

	add(5, "main", "one", domain.StateWaitingDep)
	add(6, "release", "two", domain.StateQueued)
	for i, sha := range []string{"shared", "live", "free", "one", "two"} {
		ff.runs[repo] = append(ff.runs[repo], forge.ActionRun{ID: int64(i + 1), Event: "pull_request", HeadSHA: sha, Status: "queued"})
	}
	e.cancelPreemptedRepoQueuedCI(ctx, "acme", "app")
	if ff.runListCalls != 1 || !slices.Equal(ff.cancelledIDs, []int64{4, 5}) {
		t.Fatalf("lists=%d cancellations=%v", ff.runListCalls, ff.cancelledIDs)
	}
	events, _, err := db.ListEvents(ctx, store.EventFilter{RepoFullName: repo, Kind: string(domain.QueueEventQueuedPRCICancelled), Limit: 10})
	if err != nil || len(events) != 2 {
		t.Fatalf("events=%v err=%v", events, err)
	}
	for _, event := range events {
		if event.MessageParams["base"] != map[int]string{5: "main", 6: "release"}[event.PRNumber] {
			t.Fatalf("incorrect cancellation record: %+v", event)
		}
	}
}
