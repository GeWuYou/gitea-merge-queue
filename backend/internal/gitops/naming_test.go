package gitops

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestExecBuilder_CustomCommitMessagesAndTrailers(t *testing.T) {
	ctx := context.Background()
	bareDir, baseSHA, prSHAs := setupLocalBareFixture(t)
	builder := NewLocalExecBuilder(t.TempDir(), func(_, _ string) string { return bareDir })

	// 1. Batch merge commit with subject + MergeRail-Candidate trailer.
	res, err := builder.BuildBatchBranch(ctx, BuildBatchRequest{
		Owner:       "acme",
		Repo:        "app",
		BaseBranch:  "main",
		BaseSHA:     baseSHA,
		BatchBranch: "mq-batch-11",
		CommitStyle: "merge",
		Items: []BatchPRInput{
			{PRNumber: 1, BaseBranch: "main", HeadBranch: "feat-1", HeadSHA: prSHAs[1], Title: "feat(core): add A"},
			{PRNumber: 3, BaseBranch: "main", HeadBranch: "feat-3", HeadSHA: prSHAs[3], Title: "fix(core): Fix #12 C"},
		},
		MessageFor: func(it BatchPRInput, _ string) (string, string) {
			return fmt.Sprintf("Merge pull request '%s' (#%d) from %s into %s", it.Title, it.PRNumber, it.HeadBranch, it.BaseBranch),
				"MergeRail-Candidate: B-11"
		},
	})
	if err != nil || len(res.Included) != 2 {
		t.Fatalf("batch merge failed: res=%+v err=%v", res, err)
	}
	msg := runGitTest(t, bareDir, "log", "-1", "--format=%B", res.BatchHeadSHA)
	if !strings.Contains(msg, "Merge pull request 'fix(core): Fix #12 C' (#3) from feat-3 into main") {
		t.Fatalf("unexpected merge subject: %q", msg)
	}
	if !strings.Contains(msg, "\n\nMergeRail-Candidate: B-11") {
		t.Fatalf("expected blank line + trailer in merge commit message: %q", msg)
	}

	// 2. Squash commit with empty body omits trailer cleanly.
	sqRes, err := builder.BuildBatchBranch(ctx, BuildBatchRequest{
		Owner:       "acme",
		Repo:        "app",
		BaseBranch:  "main",
		BaseSHA:     baseSHA,
		BatchBranch: "mq-batch-12",
		CommitStyle: "squash",
		Items: []BatchPRInput{
			{PRNumber: 1, BaseBranch: "main", HeadBranch: "feat-1", HeadSHA: prSHAs[1], Title: "feat(core): add A"},
		},
		SingleCandidate: true,
		MessageFor: func(it BatchPRInput, style string) (string, string) {
			if style != "squash" {
				t.Fatalf("expected squash style, got %q", style)
			}
			return fmt.Sprintf("%s (#%d)", it.Title, it.PRNumber), ""
		},
	})
	if err != nil || len(sqRes.Included) != 1 {
		t.Fatalf("squash build failed: res=%+v err=%v", sqRes, err)
	}
	sqMsg := strings.TrimSpace(runGitTest(t, bareDir, "log", "-1", "--format=%B", sqRes.BatchHeadSHA))
	if sqMsg != "feat(core): add A (#1)" {
		t.Fatalf("expected exact single-line squash commit without trailer, got %q", sqMsg)
	}
}
