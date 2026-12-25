package policy

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/GeWuYou/mergerail/internal/config"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func indexProvenance(entries []domain.PolicyFieldProvenance) map[string]domain.PolicyFieldProvenance {
	out := make(map[string]domain.PolicyFieldProvenance, len(entries))
	for _, e := range entries {
		out[e.Field] = e
	}
	return out
}

func TestComputePolicyProvenanceFourLayersAndDraft(t *testing.T) {
	defaults := domain.DefaultGlobalPolicy()
	global := defaults
	global.EnrollmentMode = "auto_ready"
	global.PreemptOnUrgent = true
	global.CITimeoutMin = 25

	batchTrue := true
	maxSize5 := 5
	preemptFalse := false
	repoFile := &domain.RepoOverride{
		MergeMethod:     "squash",
		BatchEnabled:    &batchTrue,
		BatchMaxSize:    &maxSize5,
		PreemptOnUrgent: &preemptFalse,
		FreezeWindows: []domain.FreezeWindow{
			{Name: "Weekend Freeze", DaysOfWeek: []int{6}, StartUTC: "00:00", EndUTC: "23:59"},
		},
	}

	dryRunFalse := false
	specDepth3 := 3
	preemptTrue := true
	repoOverride := &domain.RepoOverride{
		DryRun:           &dryRunFalse,
		SpeculativeDepth: &specDepth3,
		PreemptOnUrgent:  &preemptTrue,
		Paused:           true,
	}

	reqApprovals := true
	pausedFalse := false
	draft := &domain.RepoOverride{
		BatchFallbackStrategy:         "serial",
		RequireApprovalsBeforeEnqueue: &reqApprovals,
		PausedOverride:                &pausedFalse,
	}

	prov := indexProvenance(ComputePolicyProvenance(defaults, global, repoFile, repoOverride, draft))

	assertEntry := func(field, wantSource string, wantVal any) {
		t.Helper()
		got, ok := prov[field]
		if !ok {
			t.Fatalf("missing provenance entry for %q", field)
		}
		if got.Source != wantSource {
			t.Fatalf("field %q: expected source %q, got %q (value=%v)", field, wantSource, got.Source, got.Value)
		}
		if wantVal != nil && got.Value != wantVal {
			t.Fatalf("field %q: expected value %v (%T), got %v (%T)", field, wantVal, wantVal, got.Value, got.Value)
		}
	}

	// Default layer (unchanged across all layers).
	assertEntry("update_style", ProvenanceDefault, "merge")
	assertEntry("enabled", ProvenanceDefault, true)

	// Global layer (differs from default, not overridden below).
	assertEntry("enrollment_mode", ProvenanceGlobal, "auto_ready")
	assertEntry("ci_timeout_min", ProvenanceGlobal, 25)

	// Repo file (.mergerail.toml) layer.
	assertEntry("merge_method", ProvenanceRepoFile, "squash")
	assertEntry("batch_enabled", ProvenanceRepoFile, true)
	assertEntry("batch_max_size", ProvenanceRepoFile, 5)
	assertEntry("freeze_windows", ProvenanceRepoFile, nil)

	// Live DB repo_override layer (overrides repo_file preempt_on_urgent=false -> true).
	assertEntry("dry_run", ProvenanceRepoOverride, false)
	assertEntry("speculative_depth", ProvenanceRepoOverride, 3)
	assertEntry("preempt_on_urgent", ProvenanceRepoOverride, true)

	// Draft simulation layer (highest precedence, including unpausing via PausedOverride).
	assertEntry("batch_fallback_strategy", ProvenanceDraft, "serial")
	assertEntry("require_approvals_before_enqueue", ProvenanceDraft, true)
	assertEntry("paused", ProvenanceDraft, false)
}

func TestManagerSimulateEffectiveAndPreemptOnUrgentPrecedence(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "policy-prov.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	gp := domain.DefaultGlobalPolicy()
	gp.EnrollmentMode = "auto_ready"
	gp.PreemptOnUrgent = false
	cli := &stubFileClient{files: map[string][]byte{
		".mergerail.toml": []byte("preempt_on_urgent = true\nbatch_enabled = true\nbatch_max_size = 4\n"),
	}}
	mgr, err := NewManager(ctx, st, cli, &config.BootstrapPolicy{Global: gp})
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	// Layer 1+2 (Global + TOML): TOML sets preempt_on_urgent=true.
	eff, provList := mgr.SimulateEffective(ctx, nil, "acme", "app", "main", nil)
	prov := indexProvenance(provList)
	if !eff.PreemptOnUrgent || prov["preempt_on_urgent"].Source != ProvenanceRepoFile {
		t.Fatalf("expected repo_file preempt_on_urgent=true, got eff=%v prov=%+v", eff.PreemptOnUrgent, prov["preempt_on_urgent"])
	}
	if eff.EnrollmentMode != "auto_ready" || prov["enrollment_mode"].Source != ProvenanceGlobal {
		t.Fatalf("expected global enrollment_mode=auto_ready, got eff=%q prov=%+v", eff.EnrollmentMode, prov["enrollment_mode"])
	}

	// Layer 3 (DB repo_override) overrides TOML preempt_on_urgent=true -> false.
	falseVal := false
	if _, err := mgr.UpsertRepoOverride(ctx, domain.RepoOverride{
		RepoFullName:    "acme/app",
		PreemptOnUrgent: &falseVal,
	}); err != nil {
		t.Fatalf("upsert override: %v", err)
	}
	eff, provList = mgr.SimulateEffective(ctx, nil, "acme", "app", "main", nil)
	prov = indexProvenance(provList)
	if eff.PreemptOnUrgent || prov["preempt_on_urgent"].Source != ProvenanceRepoOverride {
		t.Fatalf("expected repo_override preempt_on_urgent=false, got eff=%v prov=%+v", eff.PreemptOnUrgent, prov["preempt_on_urgent"])
	}

	// Layer 4 (Draft) overrides DB repo_override without mutating stored override.
	trueVal := true
	draft := &domain.RepoOverride{
		PreemptOnUrgent: &trueVal,
		MergeMethod:     "rebase",
	}
	eff, provList = mgr.SimulateEffective(ctx, nil, "acme", "app", "main", draft)
	prov = indexProvenance(provList)
	if !eff.PreemptOnUrgent || prov["preempt_on_urgent"].Source != ProvenanceDraft {
		t.Fatalf("expected draft preempt_on_urgent=true, got eff=%v prov=%+v", eff.PreemptOnUrgent, prov["preempt_on_urgent"])
	}
	if eff.MergeMethod != "rebase" || prov["merge_method"].Source != ProvenanceDraft {
		t.Fatalf("expected draft merge_method=rebase, got eff=%q prov=%+v", eff.MergeMethod, prov["merge_method"])
	}

	// Confirm persisted effective policy was untouched by draft simulation.
	liveEff := mgr.Effective(ctx, "acme", "app", "main")
	if liveEff.PreemptOnUrgent || liveEff.MergeMethod == "rebase" {
		t.Fatalf("SimulateEffective mutated persisted policy: %+v", liveEff)
	}
}
