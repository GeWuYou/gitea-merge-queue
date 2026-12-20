package scheduler

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/gitops"
)

func TestForgeReferenceHygiene(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to locate test file")
	}
	internalDir := filepath.Clean(filepath.Join(filepath.Dir(thisFile), ".."))
	dirs := []string{
		filepath.Join(internalDir, "scheduler"),
		filepath.Join(internalDir, "gitops"),
	}
	forbidden := []string{
		"Batch #%d",
		"batch #%d",
		"Candidate #%d",
		"candidate #%d",
		"Attempt #%d",
		"attempt #%d",
		"[Merge Queue]",
		"Merge Queue Batch",
	}

	fset := token.NewFileSet()
	for _, dir := range dirs {
		inspectDirForgeReferenceHygiene(t, fset, dir, forbidden)
	}
}

func inspectDirForgeReferenceHygiene(t *testing.T, fset *token.FileSet, dir string, forbidden []string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatalf("glob %s: %v", dir, err)
	}
	for _, path := range matches {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		inspectFileForgeReferenceHygiene(t, fset, path, forbidden)
	}
}

func inspectFileForgeReferenceHygiene(t *testing.T, fset *token.FileSet, path string, forbidden []string) {
	t.Helper()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		val, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		for _, pat := range forbidden {
			if strings.Contains(val, pat) {
				pos := fset.Position(lit.Pos())
				t.Errorf("%s:%d contains forbidden internal reference pattern %q in literal %q", pos.Filename, pos.Line, pat, val)
			}
		}
		return true
	})
}

func TestCandidatePRNamingAndCommitTemplateHygiene(t *testing.T) {
	eff := domain.EffectivePolicy{GlobalPolicy: domain.DefaultGlobalPolicy()}
	batchRow := domain.QueueBatch{
		ID:        "11",
		MemberPRs: []int{495, 496},
	}
	included := []gitops.BuiltMember{
		{PRNumber: 495, HeadSHA: "1111111aaaaaaa"},
		{PRNumber: 496, HeadSHA: "2222222bbbbbbb"},
	}
	candByPR := map[int]domain.QueueItem{
		495: {PRNumber: 495, Title: "fix(ui): Closes #12 overflow", HeadBranch: "fix/overflow"},
		496: {PRNumber: 496, Title: "feat(core): add overdrive", HeadBranch: "feat/overdrive"},
	}

	title, body := buildCandidatePRTitleAndBody(eff, batchRow, domain.CandidateKindBatch, "main", "deadbeef1234", included, candByPR)
	if strings.Contains(title, "#11") || strings.Contains(body, "#11") {
		t.Fatalf("candidate PR must never reference internal #11: title=%q body=%q", title, body)
	}
	if title != "[MergeRail] batch B-11 · #495, #496 → main" {
		t.Fatalf("unexpected default candidate PR title: %q", title)
	}
	if !strings.Contains(body, "Automated MergeRail candidate **B-11** (batch)") {
		t.Fatalf("expected B-11 header in candidate PR body:\n%s", body)
	}
	if !strings.Contains(body, "- #495 — `fix(ui): Closes #12 overflow` (`1111111`)") {
		t.Fatalf("expected code-span wrapped member PR title in body:\n%s", body)
	}

	// Custom template with {first_title} must neutralize #12 in PR title while keeping real {members}.
	customPRTitle := "[MergeRail] {first_title} ({members})"
	eff.Naming.CandidatePRTitle = &customPRTitle
	titleCustom, _ := buildCandidatePRTitleAndBody(eff, batchRow, domain.CandidateKindSingle, "main", "deadbeef1234", included[:1], candByPR)
	if strings.Contains(titleCustom, "#12") {
		t.Fatalf("PR title must neutralize #12 in first_title: %q", titleCustom)
	}
	if !strings.Contains(titleCustom, "＃12") || !strings.Contains(titleCustom, "(#495, #496)") {
		t.Fatalf("unexpected custom PR title: %q", titleCustom)
	}

	// Commit message function preserves author title verbatim + appends MergeRail-Candidate trailer.
	msgFn := buildCandidateCommitMessageFunc(eff, "11", domain.CandidateKindBatch, "main")
	cTitle, cBody := msgFn(gitops.BatchPRInput{
		PRNumber: 495, BaseBranch: "main", HeadBranch: "fix/overflow", Title: "fix(ui): Closes #12 overflow",
	}, "merge")
	if cTitle != "Merge pull request 'fix(ui): Closes #12 overflow' (#495) from fix/overflow into main" {
		t.Fatalf("unexpected merge commit title: %q", cTitle)
	}
	if cBody != "MergeRail-Candidate: B-11" {
		t.Fatalf("unexpected merge commit body: %q", cBody)
	}

	sqTitle, sqBody := msgFn(gitops.BatchPRInput{
		PRNumber: 495, BaseBranch: "main", HeadBranch: "fix/overflow", Title: "fix(ui): Closes #12 overflow",
	}, "squash")
	if sqTitle != "fix(ui): Closes #12 overflow (#495)" || sqBody != "MergeRail-Candidate: B-11" {
		t.Fatalf("unexpected squash commit: title=%q body=%q", sqTitle, sqBody)
	}
}

func TestBuildSerialMergeOptionsNaming(t *testing.T) {
	eff := domain.EffectivePolicy{GlobalPolicy: domain.DefaultGlobalPolicy()}
	item := domain.QueueItem{
		ID:         "42",
		PRNumber:   495,
		BaseBranch: "main",
		HeadBranch: "feat/overdrive",
		HeadSHA:    "abcdef123456",
		Title:      "feat(core): ship overdrive (Fixes #12)",
	}
	pr := forge.PullRequest{
		Number:     495,
		BaseBranch: "main",
		HeadBranch: "feat/overdrive",
		Title:      "feat(core): ship overdrive (Fixes #12)",
	}

	mergeOpts := buildSerialMergeOptions(eff, "merge", true, item, pr)
	if mergeOpts.Title != "Merge pull request 'feat(core): ship overdrive (Fixes #12)' (#495) from feat/overdrive into main" {
		t.Fatalf("unexpected serial merge title: %q", mergeOpts.Title)
	}
	if mergeOpts.Message != "MergeRail-Attempt: A-42" {
		t.Fatalf("unexpected serial merge trailer: %q", mergeOpts.Message)
	}

	squashOpts := buildSerialMergeOptions(eff, "squash", false, item, pr)
	if squashOpts.Title != "feat(core): ship overdrive (Fixes #12) (#495)" || squashOpts.Message != "MergeRail-Attempt: A-42" {
		t.Fatalf("unexpected serial squash opts: %+v", squashOpts)
	}

	for _, method := range []string{"fast-forward-only", "rebase"} {
		opts := buildSerialMergeOptions(eff, method, false, item, pr)
		if opts.Title != "" || opts.Message != "" {
			t.Fatalf("expected empty title/message for %s, got %+v", method, opts)
		}
	}
}
