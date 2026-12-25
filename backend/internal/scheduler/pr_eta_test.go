package scheduler

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

type etaStatusTestForge struct {
	*fakeForge
	comments    []forge.IssueComment
	botID       int64
	listCalls   int
	createCalls int
	editCalls   int
	editedIDs   []int64
}

func (f *etaStatusTestForge) ListIssueComments(_ context.Context, _, _ string, _ int) ([]forge.IssueComment, error) {
	f.listCalls++
	out := make([]forge.IssueComment, len(f.comments))
	copy(out, f.comments)
	return out, nil
}

func (f *etaStatusTestForge) CreateStatusComment(_ context.Context, _, _ string, _ int, body string) error {
	f.createCalls++
	nextID := int64(200 + f.createCalls)
	f.comments = append(f.comments, forge.IssueComment{ID: nextID, UserID: f.botID, Body: body})
	return nil
}

func (f *etaStatusTestForge) EditIssueComment(_ context.Context, _, _ string, id int64, body string) error {
	f.editCalls++
	f.editedIDs = append(f.editedIDs, id)
	for i := range f.comments {
		if f.comments[i].ID == id {
			f.comments[i].Body = body
			return nil
		}
	}
	return domain.ErrNotFound
}

func TestPRStatusCommentIDCacheAnd404Recovery(t *testing.T) {
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	eng, ff, _, _ := newTestHarness(t, gp, nil)
	fc := &etaStatusTestForge{fakeForge: ff}
	eng.forge = fc
	bot, err := eng.ProbeForge(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fc.botID = bot.ID
	eng.WithPRStatusRepos([]string{"acme/app"})

	fc.comments = []forge.IssueComment{
		{ID: 55, UserID: bot.ID, Body: prStatusMarker + "\nInitial"},
	}
	key := prStatusKey{repo: "acme/app", number: 9}
	pub := eng.prStatuses

	// Update 1: cold cache -> 1 ListIssueComments + 1 EditIssueComment(55), caches commentID=55.
	pub.receive(ctx, eng, key, prStatusRequest{repo: "acme/app", number: 9, defaultBranch: "main", body: prStatusMarker + "\nStep 1"})
	if fc.listCalls != 1 || fc.editCalls != 1 || pub.deliveries[key].commentID != 55 {
		t.Fatalf("expected 1 list + 1 edit + cached ID 55, got list=%d edit=%d id=%d", fc.listCalls, fc.editCalls, pub.deliveries[key].commentID)
	}

	// Update 2 & 3: warm cache -> ZERO additional ListIssueComments calls!
	pub.receive(ctx, eng, key, prStatusRequest{repo: "acme/app", number: 9, defaultBranch: "main", body: prStatusMarker + "\nStep 2"})
	pub.receive(ctx, eng, key, prStatusRequest{repo: "acme/app", number: 9, defaultBranch: "main", body: prStatusMarker + "\nStep 3"})
	if fc.listCalls != 1 || fc.editCalls != 3 {
		t.Fatalf("expected cached commentID to avoid re-listing across updates: list=%d edit=%d", fc.listCalls, fc.editCalls)
	}

	// Simulate manual deletion of comment 55 -> EditIssueComment returns domain.ErrNotFound (404).
	// Publisher must invalidate cache, re-scan via ListIssueComments, and recreate the comment cleanly.
	fc.comments = nil
	pub.receive(ctx, eng, key, prStatusRequest{repo: "acme/app", number: 9, defaultBranch: "main", body: prStatusMarker + "\nStep 4"})
	if fc.listCalls != 2 || fc.createCalls != 1 || len(fc.comments) != 1 || !strings.Contains(fc.comments[0].Body, "Step 4") {
		t.Fatalf("expected 404 cache invalidation + re-scan + recreate, got list=%d create=%d comments=%+v", fc.listCalls, fc.createCalls, fc.comments)
	}

	// Next update discovers the newly created comment ID once, then caches it for subsequent updates.
	pub.receive(ctx, eng, key, prStatusRequest{repo: "acme/app", number: 9, defaultBranch: "main", body: prStatusMarker + "\nStep 5"})
	pub.receive(ctx, eng, key, prStatusRequest{repo: "acme/app", number: 9, defaultBranch: "main", body: prStatusMarker + "\nStep 6"})
	if fc.listCalls != 3 || pub.deliveries[key].commentID != 201 {
		t.Fatalf("expected newly recreated comment 201 to be re-cached: list=%d id=%d", fc.listCalls, pub.deliveries[key].commentID)
	}
}

func TestRollingP50ETAMathAndCaching(t *testing.T) {
	if got := medianInt([]int{300, 60, 120}); got != 120 {
		t.Fatalf("odd median = %d, want 120", got)
	}
	if got := medianInt([]int{600, 120, 180, 60}); got != 150 {
		t.Fatalf("even median = %d, want 150", got)
	}
	if got := medianInt(nil); got != 0 {
		t.Fatalf("empty median = %d, want 0", got)
	}

	// Serial: p50=120s, ahead=2 (pos #3), batch=1 -> 120 * ceil(3/1) = 360s (~6m).
	eta, ok := estimateQueueETA(120, 2, 1)
	if !ok || eta != 360*time.Second || formatETADuration(eta) != "~6m" {
		t.Fatalf("serial ETA = (%v, %v, %q), want (6m, true, ~6m)", eta, ok, formatETADuration(eta))
	}
	// Batch size 3: p50=120s, ahead=2 (pos #3) -> ceil(3/3)=1 wave -> 120s (~2m).
	eta, ok = estimateQueueETA(120, 2, 3)
	if !ok || eta != 120*time.Second || formatETADuration(eta) != "~2m" {
		t.Fatalf("batch ETA (wave 1) = (%v, %v, %q), want (2m, true, ~2m)", eta, ok, formatETADuration(eta))
	}
	// Batch size 3: p50=120s, ahead=3 (pos #4) -> ceil(4/3)=2 waves -> 240s (~4m).
	eta, ok = estimateQueueETA(120, 3, 3)
	if !ok || eta != 240*time.Second || formatETADuration(eta) != "~4m" {
		t.Fatalf("batch ETA (wave 2) = (%v, %v, %q), want (4m, true, ~4m)", eta, ok, formatETADuration(eta))
	}
	// No history -> false.
	if _, ok := estimateQueueETA(0, 1, 1); ok {
		t.Fatal("expected ok=false when p50 is 0")
	}

	// Store-backed P50 lookup & TTL caching.
	ctx := context.Background()
	gp := domain.DefaultGlobalPolicy()
	eng, _, _, st := newTestHarness(t, gp, nil)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	durations := []int{90, 180, 600} // P50 = 180s (3m)
	for i, dur := range durations {
		completedAt := now.Add(-time.Duration(i+1) * time.Hour)
		_, err := st.UpsertQueueItem(ctx, domain.QueueItem{
			RepoFullName:   "acme/app",
			PRNumber:       100 + i,
			BaseBranch:     "main",
			State:          domain.StateMerged,
			MergedByQueue:  true,
			EnqueuedAt:     completedAt.Add(-time.Duration(dur+30) * time.Second),
			CIStartedAt:    completedAt.Add(-time.Duration(dur) * time.Second),
			CompletedAt:    completedAt,
			StateEnteredAt: completedAt,
			UpdatedAt:      completedAt,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	p50 := eng.repoBranchP50CISec(ctx, "acme/app", "main", now)
	if p50 != 180 {
		t.Fatalf("expected rolling P50 180s, got %d", p50)
	}
	if other := eng.repoBranchP50CISec(ctx, "acme/app", "release", now); other != 0 {
		t.Fatalf("expected 0 P50 for branch without history, got %d", other)
	}
}

func TestRenderPRStatusCardRichMetadata(t *testing.T) {
	now := time.Date(2026, 12, 25, 23, 0, 0, 0, time.UTC)
	headSHA := strings.Repeat("a", 40)
	candSHA := strings.Repeat("b", 40)

	t.Run("queued with position, freeze notice, and rolling ETA", func(t *testing.T) {
		item := domain.QueueItem{
			PRNumber:   12,
			BaseBranch: "main",
			HeadSHA:    headSHA,
			State:      domain.StateQueued,
		}
		meta := prStatusMeta{
			QueuePosition: 2,
			QueueTotal:    5,
			ActiveFreeze: &domain.FreezeWindow{
				Name:   "Friday Night",
				Reason: "Weekend release hold",
			},
			EstimatedWait: 6 * time.Minute,
		}
		body := renderPRStatusCard(item, nil, meta, now, 15)
		for _, want := range []string{
			"Waiting in the queue.",
			"Queue position: #2 of 5",
			"Merge freeze: Friday Night — Weekend release hold",
			"Estimated merge time: ~6m",
			"Head: `" + headSHA + "`",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("expected %q in status card:\n%s", want, body)
			}
		}
	})

	t.Run("waiting_dep includes Depends-On blockers and queue position", func(t *testing.T) {
		item := domain.QueueItem{
			PRNumber:   15,
			BaseBranch: "main",
			HeadSHA:    headSHA,
			State:      domain.StateWaitingDep,
			DependsOn:  []int{14, 11},
		}
		meta := prStatusMeta{QueuePosition: 3, QueueTotal: 3}
		body := renderPRStatusCard(item, nil, meta, now, 15)
		if !strings.Contains(body, "Waiting for dependencies.") ||
			!strings.Contains(body, "Queue position: #3 of 3") ||
			!strings.Contains(body, "Depends-On: #11, #14") {
			t.Fatalf("unexpected WAITING_DEP card:\n%s", body)
		}
	})

	t.Run("active train candidate shows B-ref and train slot", func(t *testing.T) {
		item := domain.QueueItem{
			PRNumber:   20,
			BaseBranch: "main",
			HeadSHA:    headSHA,
			BatchID:    "42",
			State:      domain.StateWaitingCI,
		}
		batch := &domain.QueueBatch{
			ID:                   "42",
			State:                domain.BatchWaitingCI,
			TrainPosition:        1,
			InitialTrainPosition: 1,
			BatchHeadSHA:         candSHA,
		}
		meta := prStatusMeta{EstimatedWait: 3 * time.Minute}
		body := renderPRStatusCard(item, batch, meta, now, 15)
		if !strings.Contains(body, "Candidate: B-42 · train #1 (`"+candSHA+"`)") ||
			!strings.Contains(body, "Estimated merge time: ~3m") {
			t.Fatalf("unexpected train candidate card:\n%s", body)
		}
		if strings.Contains(body, "Queue position:") {
			t.Fatalf("active item should not show queued position:\n%s", body)
		}
	})
}
