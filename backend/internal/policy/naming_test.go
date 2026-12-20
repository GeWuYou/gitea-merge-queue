package policy

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func TestResolveNamingFourLayersAndTOML(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "policy.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	fc := &stubFileClient{files: map[string][]byte{
		".mergerail.toml": []byte(`
[naming]
candidate_pr_title = "chore(mq): {members} ({ref})"
merge_commit_body = ""
`),
	}}
	pm, err := NewManager(ctx, st, fc, nil)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	// Layer 2: global override on squash_commit_title and candidate_pr_title.
	gp := pm.Global()
	gCand := "[Global] {ref} {members}"
	gSquash := "squash: {title} ({pr})"
	gp.Naming = domain.NamingTemplates{
		CandidatePRTitle:  &gCand,
		SquashCommitTitle: &gSquash,
	}
	if _, err := pm.UpdateGlobal(ctx, gp); err != nil {
		t.Fatalf("update global: %v", err)
	}

	// Layer 4: DB repo override on merge_commit_title.
	ovMerge := "chore(merge): {title} ({pr})"
	if _, err := pm.UpsertRepoOverride(ctx, domain.RepoOverride{
		RepoFullName: "acme/app",
		Naming:       domain.NamingTemplates{MergeCommitTitle: &ovMerge},
	}); err != nil {
		t.Fatalf("upsert repo override: %v", err)
	}

	resolved := pm.ResolveNaming(ctx, "acme", "app", "main")
	if resolved.Scope != "repo" || resolved.Repo != "acme/app" {
		t.Fatalf("unexpected resolved header: %+v", resolved)
	}
	bySlot := make(map[domain.NamingSlot]domain.ResolvedNamingSlot, len(resolved.Slots))
	for _, s := range resolved.Slots {
		bySlot[s.Slot] = s
	}

	if got := bySlot[domain.SlotCandidatePRTitle]; got.Source != domain.NamingSourceTOML || got.Template != "chore(mq): {members} ({ref})" {
		t.Fatalf("candidate_pr_title expected toml override over global, got %+v", got)
	}
	if got := bySlot[domain.SlotMergeCommitBody]; got.Source != domain.NamingSourceTOML || got.Template != "" {
		t.Fatalf("merge_commit_body expected explicit empty string from toml, got %+v", got)
	}
	if got := bySlot[domain.SlotMergeCommitTitle]; got.Source != domain.NamingSourceOverride || got.Template != ovMerge {
		t.Fatalf("merge_commit_title expected db override, got %+v", got)
	}
	if got := bySlot[domain.SlotSquashCommitTitle]; got.Source != domain.NamingSourceGlobal || got.Template != gSquash {
		t.Fatalf("squash_commit_title expected global, got %+v", got)
	}
	if got := bySlot[domain.SlotSquashCommitBody]; got.Source != domain.NamingSourceDefault || got.Template != "{trailers}" {
		t.Fatalf("squash_commit_body expected default, got %+v", got)
	}

	// Invalid TOML naming template is rejected (ignored safely by repoConfigCache.Fetch).
	badCache := newRepoConfigCache(0)
	badFC := &stubFileClient{files: map[string][]byte{
		".mergerail.toml": []byte("[naming]\ncandidate_pr_title = \"[Bad] #{ref}\"\n"),
	}}
	if ov := badCache.Fetch(ctx, badFC, "acme", "bad", "main"); ov != nil {
		t.Fatalf("expected invalid .mergerail.toml naming template to be rejected, got %+v", ov)
	}
}
