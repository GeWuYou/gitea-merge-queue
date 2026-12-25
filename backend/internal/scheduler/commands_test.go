package scheduler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/policy"
	"github.com/GeWuYou/mergerail/internal/store"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

type cmdReaction struct {
	commentID int64
	reaction  string
}

type commandFakeForge struct {
	*fakeForge
	perms       map[string]string
	permErr     error
	reactions   []cmdReaction
	reactionErr error
}

var _ forge.CommentCommandSupport = (*commandFakeForge)(nil)

func newCommandFakeForge() *commandFakeForge {
	return &commandFakeForge{
		fakeForge: newFakeForge(),
		perms:     make(map[string]string),
	}
}

func (f *commandFakeForge) GetCollaboratorPermission(_ context.Context, _, _, username string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.permErr != nil {
		return "", f.permErr
	}
	if p, ok := f.perms[strings.ToLower(username)]; ok {
		return p, nil
	}
	return "none", nil
}

func (f *commandFakeForge) AddCommentReaction(_ context.Context, _, _ string, commentID int64, reaction string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.reactionErr != nil {
		return f.reactionErr
	}
	f.reactions = append(f.reactions, cmdReaction{commentID: commentID, reaction: reaction})
	return nil
}

func newCommandTestEnv(t *testing.T, mutate func(*domain.GlobalPolicy)) (*Engine, *sqlite.Store, *commandFakeForge) {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "commands.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	gp := domain.DefaultGlobalPolicy()
	gp.DryRun = false
	gp.PRCommandsEnabled = true
	if mutate != nil {
		mutate(&gp)
	}
	if err := st.SeedGlobalPolicy(ctx, gp); err != nil {
		t.Fatalf("seed global policy: %v", err)
	}
	ff := newCommandFakeForge()
	ff.addRepo("acme/app", "base-sha")
	pm, err := policy.NewManager(ctx, st, ff, nil)
	if err != nil {
		t.Fatalf("new policy manager: %v", err)
	}
	eng := NewEngine(st, ff, pm, nil, slog.New(slog.NewTextHandler(io.Discard, nil))).
		WithForgeURLs("http://gitea-internal:3000", "https://git.example.com")
	now := time.Date(2026, 12, 22, 18, 30, 0, 0, time.UTC)
	eng.now = func() time.Time { return now }
	_, _ = eng.ProbeForge(ctx)
	return eng, st, ff
}

func TestParsePRCommand(t *testing.T) {
	cases := []struct {
		body    string
		wantCmd string
		wantOK  bool
	}{
		{"/mergerail status", "status", true},
		{"\n\n  /MergeRail   RETRY now\nmore text", "retry", true},
		{"/MERGERAIL promote", "promote", true},
		{"/mergerail hold", "hold", true},
		{"/mergerail dequeue", "dequeue", true},
		{"/mergerail", "", false},
		{"/mergerailbot status", "", false},
		{"Looks good!\n/mergerail retry", "", false},
		{"   \n  ", "", false},
	}
	for _, tc := range cases {
		cmd, ok := ParsePRCommand(tc.body)
		if cmd != tc.wantCmd || ok != tc.wantOK {
			t.Fatalf("ParsePRCommand(%q) = (%q, %v), want (%q, %v)", tc.body, cmd, ok, tc.wantCmd, tc.wantOK)
		}
	}
}

func TestPRCommandIgnoreBotAndDisabledPolicy(t *testing.T) {
	ctx := context.Background()
	eng, _, ff := newCommandTestEnv(t, nil)
	ff.perms["merge-queue-bot"] = "admin"
	ff.perms["alice"] = "admin"

	// Bot self-comment must be ignored silently.
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 1, CommentID: 10, Author: "merge-queue-bot", Body: "/mergerail status",
	})
	if len(ff.comments) != 0 || len(ff.reactions) != 0 {
		t.Fatalf("expected bot self-comment ignored, got comments=%v reactions=%v", ff.comments, ff.reactions)
	}

	// Non-command comment ignored silently.
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 1, CommentID: 11, Author: "alice", Body: "LGTM!",
	})
	if len(ff.comments) != 0 {
		t.Fatalf("expected non-command comment ignored")
	}

	// Disabled policy ignored silently.
	disabled := false
	_, _ = eng.policy.UpsertRepoOverride(ctx, domain.RepoOverride{RepoFullName: "acme/app", PRCommandsEnabled: &disabled})
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 1, CommentID: 12, Author: "alice", Body: "/mergerail status",
	})
	if len(ff.comments) != 0 || len(ff.reactions) != 0 {
		t.Fatalf("expected disabled pr_commands_enabled to ignore command silently")
	}
}

func TestPRCommandStatusSummaryAndURLRewrite(t *testing.T) {
	ctx := context.Background()
	eng, st, ff := newCommandTestEnv(t, nil)
	ff.perms["viewer"] = "read"
	ff.perms["outsider"] = "none"

	now := eng.now()
	batch, err := st.CreateBatch(ctx, domain.QueueBatch{
		RepoFullName: "acme/app", BaseBranch: "main", BaseSHA: "base-sha",
		BatchBranch: "mq-batch-test", BatchPRNumber: 99, BatchHeadSHA: "batch-sha",
		State: domain.BatchWaitingCI, MemberPRs: []int{7},
		CreatedAt: now, StateEnteredAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	_, err = st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName:   "acme/app",
		PRNumber:       7,
		BaseBranch:     "main",
		HeadBranch:     "feat-7",
		HeadSHA:        "abc1234",
		Title:          "Add feature",
		Author:         "viewer",
		State:          domain.StateWaitingCI,
		PriorityWeight: 50,
		BatchID:        batch.ID,
		LastCISummary:  "Running CI",
		LastCIURL:      "http://gitea-internal:3000/acme/app/actions/runs/9",
		CIObservation: domain.CIObservation{
			Reason:  "ci_failed",
			HeadSHA: "abc1234",
			FailedJobs: []domain.FailedJobSummary{{
				ID: 101, Name: "unit-test", Conclusion: "failure", URL: "http://gitea-internal:3000/acme/app/actions/runs/9/jobs/101",
			}},
		},
		EnqueuedAt:     now,
		StateEnteredAt: now,
		UpdatedAt:      now,
	})
	if err != nil {
		t.Fatalf("upsert queue item: %v", err)
	}

	// Read user gets concise status with rewritten public URLs and safe B-... ref.
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 7, CommentID: 20, Author: "viewer", Body: "/mergerail status",
	})
	if len(ff.comments) != 1 {
		t.Fatalf("expected 1 status comment, got %d", len(ff.comments))
	}
	reply := ff.comments[0]
	for _, want := range []string{"WAITING_CI", domain.FormatCandidateRef(batch.ID), "https://git.example.com/acme/app/actions/runs/9", "unit-test", "https://git.example.com/acme/app/actions/runs/9/jobs/101", "/mergerail retry"} {
		if !strings.Contains(reply, want) {
			t.Fatalf("status reply missing %q:\n%s", want, reply)
		}
	}
	if strings.Contains(reply, "gitea-internal") {
		t.Fatalf("status reply leaked internal forge URL:\n%s", reply)
	}
	if len(ff.reactions) != 1 || ff.reactions[0].reaction != "eyes" {
		t.Fatalf("expected eyes reaction, got %+v", ff.reactions)
	}

	// Explicit "none" user is rejected from status.
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 7, CommentID: 21, Author: "outsider", Body: "/mergerail status",
	})
	if len(ff.comments) != 2 || !strings.Contains(ff.comments[1], "read permission") {
		t.Fatalf("expected none permission rejected for status, got %v", ff.comments)
	}

	// Permission lookup error must fail closed on /mergerail status too!
	ff.permErr = errors.New("forge 500")
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 7, CommentID: 22, Author: "viewer", Body: "/mergerail status",
	})
	if len(ff.comments) != 3 || !strings.Contains(ff.comments[2], "could not verify repository read permission") {
		t.Fatalf("expected permission error on status to fail closed without leaking queue state, got %v", ff.comments)
	}
	if strings.Contains(ff.comments[2], "WAITING_CI") {
		t.Fatalf("status error leaked queue state: %s", ff.comments[2])
	}
}

func TestPRCommandWritePermissionsFailClosedAndAudit(t *testing.T) {
	ctx := context.Background()
	eng, st, ff := newCommandTestEnv(t, nil)
	ff.perms["reader"] = "read"
	ff.perms["outsider"] = "none"

	now := eng.now()
	_, _ = st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 5, BaseBranch: "main", HeadBranch: "pr-5", HeadSHA: "sha-5",
		State: domain.StateQueued, PriorityWeight: 50, EnqueuedAt: now, StateEnteredAt: now, UpdatedAt: now,
	})

	// Read-only user cannot promote.
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 5, CommentID: 30, Author: "reader", Body: "/mergerail promote",
	})
	it, _ := st.GetOpenQueueItem(ctx, "acme/app", 5)
	if it == nil || it.PriorityWeight != 50 {
		t.Fatalf("unauthorized user mutated queue item: %+v", it)
	}
	if len(ff.reactions) != 1 || ff.reactions[0].reaction != "-1" {
		t.Fatalf("expected -1 reaction on unauthorized command, got %+v", ff.reactions)
	}
	if len(ff.comments) != 1 || !strings.Contains(ff.comments[0], "`write` or `admin`") {
		t.Fatalf("expected permission-required comment, got %v", ff.comments)
	}

	// Permission lookup error must fail closed too!
	ff.permErr = errors.New("forge 500")
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 5, CommentID: 31, Author: "admin-user", Body: "/mergerail dequeue",
	})
	if it2, _ := st.GetOpenQueueItem(ctx, "acme/app", 5); it2 == nil {
		t.Fatalf("permission check error must fail closed and NOT dequeue PR #5")
	}

	audits, _, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Action: string(domain.AuditActionPRCommand), Limit: 10})
	if err != nil || len(audits) != 2 {
		t.Fatalf("expected 2 denied security audit entries, got %d (err=%v)", len(audits), err)
	}
	for _, a := range audits {
		if a.Result != domain.AuditResultDenied {
			t.Fatalf("expected denied audit result, got %+v", a)
		}
	}
}

func TestPRCommandAllWriteSubcommandsAndReactionResilience(t *testing.T) {
	ctx := context.Background()
	eng, st, ff := newCommandTestEnv(t, nil)
	ff.perms["maintainer"] = "write"
	ff.perms["owner"] = "admin"
	// Make reactions fail on purpose to verify best-effort resilience!
	ff.reactionErr = errors.New("reactions disabled")

	ff.addPR("acme/app", forge.PullRequest{
		Number: 10, State: "open", Title: "Test PR", Author: "dev", BaseBranch: "main", HeadBranch: "pr-10", HeadSHA: "sha-10",
		Mergeable: true, Labels: []forge.Label{{ID: 2, Name: "merge-queue:failed"}},
	})

	// 1. /mergerail retry (write user)
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 10, CommentID: 40, Author: "maintainer", Body: "/mergerail retry",
	})
	prAfterRetry, _ := ff.GetPull(ctx, "acme", "app", 10)
	if !prAfterRetry.HasLabel("merge-queue") || prAfterRetry.HasLabel("merge-queue:failed") {
		t.Fatalf("expected retry to add queue label and remove failed label, got labels=%+v", prAfterRetry.Labels)
	}

	// Enqueue PR #10 in store so promote/hold/dequeue operate on an open item.
	now := eng.now()
	_, _ = st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 10, BaseBranch: "main", HeadBranch: "pr-10", HeadSHA: "sha-10",
		State: domain.StateQueued, PriorityWeight: 50, EnqueuedAt: now, StateEnteredAt: now, UpdatedAt: now,
	})

	// 2. /mergerail promote (admin user)
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 10, CommentID: 41, Author: "owner", Body: "/mergerail promote",
	})
	it, _ := st.GetOpenQueueItem(ctx, "acme/app", 10)
	if it == nil || it.PriorityWeight != -10 || it.PriorityLabel != "manual/promoted" {
		t.Fatalf("expected promoted weight -10, got %+v", it)
	}

	assertPRCommandAudits(t, st, 2, "acme/app", 10)
}

func TestPRCommandHoldUnholdAndDequeue(t *testing.T) {
	ctx := context.Background()
	eng, st, ff := newCommandTestEnv(t, nil)
	ff.perms["maintainer"] = "write"
	ff.perms["owner"] = "admin"
	ff.addPR("acme/app", forge.PullRequest{
		Number: 12, State: "open", Title: "Hold PR", Author: "dev", BaseBranch: "main", HeadBranch: "pr-12", HeadSHA: "sha-12", Mergeable: true,
	})
	now := eng.now()
	_, _ = st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 12, BaseBranch: "main", HeadBranch: "pr-12", HeadSHA: "sha-12",
		State: domain.StateQueued, PriorityWeight: 50, EnqueuedAt: now, StateEnteredAt: now, UpdatedAt: now,
	})

	// /mergerail hold -> adds paused label and removes open queue item.
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 12, CommentID: 42, Author: "maintainer", Body: "/mergerail hold",
	})
	if it, _ := st.GetOpenQueueItem(ctx, "acme/app", 12); it != nil {
		t.Fatalf("expected hold to remove PR #12 from open queue, got %+v", it)
	}
	if prAfterHold, _ := ff.GetPull(ctx, "acme", "app", 12); !prAfterHold.HasLabel("merge-queue:paused") {
		t.Fatalf("expected hold to add merge-queue:paused label, got %+v", prAfterHold.Labels)
	}

	// /mergerail unhold -> removes paused label.
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 12, CommentID: 43, Author: "maintainer", Body: "/mergerail unhold",
	})
	if prAfterUnhold, _ := ff.GetPull(ctx, "acme", "app", 12); prAfterUnhold.HasLabel("merge-queue:paused") {
		t.Fatalf("expected unhold to remove merge-queue:paused label, got %+v", prAfterUnhold.Labels)
	}

	// /mergerail dequeue -> cleanly removes open queue item and queue label WITHOUT stamping merge-queue:failed.
	ff.pulls["acme/app#12"].Labels = []forge.Label{{ID: 1, Name: "merge-queue"}}
	_, _ = st.UpsertQueueItem(ctx, domain.QueueItem{
		RepoFullName: "acme/app", PRNumber: 12, BaseBranch: "main", HeadBranch: "pr-12", HeadSHA: "sha-12",
		State: domain.StateQueued, PriorityWeight: 50, EnqueuedAt: now, StateEnteredAt: now, UpdatedAt: now,
	})
	eng.HandlePRCommentCommand(ctx, PRCommentCommandEvent{
		Owner: "acme", Repo: "app", PRNumber: 12, CommentID: 44, Author: "owner", Body: "/mergerail dequeue",
	})
	if it, _ := st.GetOpenQueueItem(ctx, "acme/app", 12); it != nil {
		t.Fatalf("expected dequeue to remove PR #12, got %+v", it)
	}
	if prAfterDequeue, _ := ff.GetPull(ctx, "acme", "app", 12); prAfterDequeue.HasLabel("merge-queue") || prAfterDequeue.HasLabel("merge-queue:failed") {
		t.Fatalf("expected dequeue to remove merge-queue without stamping merge-queue:failed, got labels=%+v", prAfterDequeue.Labels)
	}
	assertPRCommandAudits(t, st, 3, "acme/app", 12)
}

func assertPRCommandAudits(t *testing.T, st *sqlite.Store, wantAudits int, repo string, prNum int) {
	t.Helper()
	ctx := context.Background()
	audits, _, err := st.ListSecurityAudits(ctx, domain.SecurityAuditFilter{Action: string(domain.AuditActionPRCommand), Limit: 20})
	if err != nil || len(audits) != wantAudits {
		t.Fatalf("expected %d successful security audit entries, got %d (err=%v)", wantAudits, len(audits), err)
	}
	for _, a := range audits {
		if a.Result != domain.AuditResultSuccess || (a.ActorName != "maintainer" && a.ActorName != "owner") {
			t.Fatalf("unexpected security audit record: %+v", a)
		}
	}
	events, _, err := st.ListEvents(ctx, store.EventFilter{RepoFullName: repo, PRNumber: prNum, Limit: 20})
	if err != nil || len(events) < wantAudits {
		t.Fatalf("expected >=%d audit events for PR #%d, got %d (err=%v)", wantAudits, prNum, len(events), err)
	}
	for _, ev := range events {
		if ev.Actor == "maintainer" || ev.Actor == "owner" {
			return
		}
	}
	t.Fatalf("expected commenter actor attribution in audit_events, got %+v", events)
}
