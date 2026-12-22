package domain

import (
	"errors"
	"testing"
	"time"
)

func TestGlobalPolicyValidationAndOverrides(t *testing.T) {
	def := DefaultGlobalPolicy()
	if err := def.Validate(); err != nil {
		t.Fatalf("DefaultGlobalPolicy should be valid: %v", err)
	}

	invalidCases := []struct {
		name   string
		mutate func(*GlobalPolicy)
	}{
		{"enrollment_mode", func(p *GlobalPolicy) { p.EnrollmentMode = "magic" }},
		{"merge_method", func(p *GlobalPolicy) { p.MergeMethod = "octopus" }},
		{"update_style", func(p *GlobalPolicy) { p.UpdateStyle = "cherry-pick" }},
		{"delete_branch", func(p *GlobalPolicy) { p.DeleteBranchAfterMerge = "sometimes" }},
		{"required_checks_mode", func(p *GlobalPolicy) { p.RequiredChecksMode = "none" }},
		{"on_active_push", func(p *GlobalPolicy) { p.OnActivePush = "ignore" }},
		{"max_active_push_retries", func(p *GlobalPolicy) { p.MaxActivePushRetries = 21 }},
		{"ci_appear_timeout_sec", func(p *GlobalPolicy) { p.CIAppearTimeoutSec = 5 }},
		{"ci_timeout_min", func(p *GlobalPolicy) { p.CITimeoutMin = 0 }},
		{"reconcile_active_sec", func(p *GlobalPolicy) { p.ReconcileActiveSec = 1 }},
		{"reconcile_idle_sec", func(p *GlobalPolicy) { p.ReconcileIdleSec = 10 }},
		{"batch_max_size", func(p *GlobalPolicy) { p.BatchMaxSize = 1 }},
		{"batch_min_wait_sec", func(p *GlobalPolicy) { p.BatchMinWaitSec = 301 }},
		{"batch_fallback_strategy", func(p *GlobalPolicy) { p.BatchFallbackStrategy = "random" }},
		{"batch_commit_style", func(p *GlobalPolicy) { p.BatchCommitStyle = "rebase" }},
		{"speculative_depth_high", func(p *GlobalPolicy) { p.SpeculativeDepth = 5 }},
		{"speculative_depth_neg", func(p *GlobalPolicy) { p.SpeculativeDepth = -1 }},
		{"ci_flaky_retry_max_high", func(p *GlobalPolicy) { p.CIFlakyRetryMax = 4 }},
		{"ci_flaky_retry_max_neg", func(p *GlobalPolicy) { p.CIFlakyRetryMax = -1 }},
		{"ci_flaky_retry_max_failed_jobs_high", func(p *GlobalPolicy) { p.CIFlakyRetryMaxFailedJobs = 6 }},
		{"ci_flaky_retry_job_patterns_bad_glob", func(p *GlobalPolicy) { p.CIFlakyRetryJobPatterns = []string{"[bad"} }},
		{"ci_queue_wait_timeout_min_high", func(p *GlobalPolicy) { p.CIQueueWaitTimeoutMin = 1441 }},
		{"empty_queue_label", func(p *GlobalPolicy) { p.Labels.Queue = " " }},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			p := DefaultGlobalPolicy()
			tc.mutate(&p)
			if err := p.Validate(); !errors.Is(err, ErrInvalidPolicy) {
				t.Fatalf("expected ErrInvalidPolicy for %s, got %v", tc.name, err)
			}
		})
	}

	// RunnerPool & RepoOverride validation.
	if err := (RunnerPool{Name: "default", MaxActive: 2}).Validate(); err != nil {
		t.Fatalf("valid pool failed: %v", err)
	}
	if err := (RunnerPool{Name: "", MaxActive: 2}).Validate(); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for empty pool name, got %v", err)
	}
	if err := (RunnerPool{Name: "p", MaxActive: 0}).Validate(); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for zero max_active, got %v", err)
	}
	testRepoOverrideValidationAndApply(t)
}

func testRepoOverrideValidationAndApply(t *testing.T) {
	t.Helper()
	dryRun := false
	ciMin := 25
	batchOn := true
	batchSize := 4
	batchWait := 30
	specDepth := 2
	queueWaitMin := 120
	earlyFailFast := true
	flakyMax := 2
	flakyMaxJobs := 3
	ovr := RepoOverride{
		Paused:                    true,
		DryRun:                    &dryRun,
		EnrollmentMode:            "auto_ready",
		MergeMethod:               "squash",
		UpdateStyle:               "rebase",
		DeleteBranchAfterMerge:    "true",
		RequiredChecksMode:        "explicit",
		ExplicitRequiredChecks:    []string{"ci/test"},
		OnActivePush:              "eject",
		CITimeoutMin:              &ciMin,
		CIQueueWaitTimeoutMin:     &queueWaitMin,
		CIEarlyFailFast:           &earlyFailFast,
		CIFlakyRetryMax:           &flakyMax,
		CIFlakyRetryMaxFailedJobs: &flakyMaxJobs,
		CIFlakyRetryJobPatterns:   []string{"e2e-*", "flaky/*"},
		BatchEnabled:              &batchOn,
		BatchMaxSize:              &batchSize,
		BatchMinWaitSec:           &batchWait,
		BatchFallbackStrategy:     "serial",
		BatchCommitStyle:          "squash",
		SpeculativeDepth:          &specDepth,
	}
	if err := ovr.Validate(); err != nil {
		t.Fatalf("valid RepoOverride failed: %v", err)
	}
	badTimeout := 500
	if err := (RepoOverride{CITimeoutMin: &badTimeout}).Validate(); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for bad override ci_timeout_min")
	}
	badDepth := 0
	if err := (RepoOverride{SpeculativeDepth: &badDepth}).Validate(); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for bad override speculative_depth")
	}

	eff := EffectivePolicy{GlobalPolicy: DefaultGlobalPolicy()}.ApplyOverride(&ovr)
	if !eff.Paused || eff.DryRun || eff.MergeMethod != "squash" || eff.CITimeoutMin != 25 || !eff.BatchEnabled || eff.BatchMaxSize != 4 || eff.BatchCommitStyle != "squash" || eff.SpeculativeDepth != 2 {
		t.Fatalf("override not applied cleanly: %+v", eff)
	}
	if !eff.CIEarlyFailFast || eff.CIQueueWaitTimeoutMin != 120 || eff.CIFlakyRetryMax != 2 || eff.EffectiveCIFlakyRetryMaxFailedJobs() != 3 || len(eff.CIFlakyRetryJobPatterns) != 2 {
		t.Fatalf("CI resilience override not applied cleanly: %+v", eff)
	}
	if eff.EffectiveEnrollmentMode() != "auto_ready" || eff.EffectiveBatchMaxSize() != 4 || eff.EffectiveBatchFallbackStrategy() != "serial" || eff.EffectiveBatchCommitStyle() != "squash" || eff.EffectiveSpeculativeDepth() != 2 {
		t.Fatalf("unexpected effective helper outputs")
	}
}

func TestPolicyMatchingPriorityAndHoldLabels(t *testing.T) {
	p := DefaultGlobalPolicy()
	p.RepoAllowlist = []string{"acme/*"}
	p.RepoDenylist = []string{"acme/secret-*"}

	if !p.IsRepoAllowed("Acme/Web") {
		t.Fatalf("expected case-insensitive allowlist match")
	}
	if p.IsRepoAllowed("acme/secret-ops") {
		t.Fatalf("expected denylist to take precedence over allowlist")
	}
	if p.IsRepoAllowed("other/repo") {
		t.Fatalf("expected non-matching repo to be rejected")
	}

	w, lbl := p.ResolvePriority([]string{"priority/low", "priority/high"})
	if w != 10 || lbl != "priority/high" {
		t.Fatalf("expected lowest weight priority/high (10), got %d %q", w, lbl)
	}
	w, lbl = p.ResolvePriority([]string{"unrelated"})
	if w != DefaultPriorityWeight || lbl != "" {
		t.Fatalf("expected default priority weight, got %d %q", w, lbl)
	}

	if got, ok := p.HasHoldLabel([]string{"feature", "WIP"}); !ok || got != "WIP" {
		t.Fatalf("expected case-insensitive hold label match, got %q %v", got, ok)
	}
	if got, ok := p.HasHoldLabel([]string{"merge-queue:paused"}); !ok || got != "merge-queue:paused" {
		t.Fatalf("expected paused label match, got %q %v", got, ok)
	}
}

func TestStateHelpersEjectClassificationTimingsAndOrdering(t *testing.T) {
	t.Run("state_helpers", testQueueAndBatchStateHelpers)
	t.Run("eject_classification", testEjectClassification)
	t.Run("timings_and_ordering", testTimingsOrderingAndAuthMode)
}

func testQueueAndBatchStateHelpers(t *testing.T) {
	if !StateWaitingCI.IsActive() || !StateWaitingCI.IsOpen() || StateWaitingCI.IsTerminal() {
		t.Fatalf("StateWaitingCI helpers incorrect")
	}
	if StateQueued.IsActive() || !StateQueued.IsOpen() || StateQueued.IsTerminal() {
		t.Fatalf("StateQueued helpers incorrect")
	}
	if StateMerged.IsActive() || StateMerged.IsOpen() || !StateMerged.IsTerminal() {
		t.Fatalf("StateMerged helpers incorrect")
	}
	if !BatchWaitingCI.IsActive() || BatchWaitingCI.IsTerminal() || BatchMerged.IsActive() || !BatchMerged.IsTerminal() {
		t.Fatalf("BatchState helpers incorrect")
	}
}

func testEjectClassification(t *testing.T) {
	cases := map[string]EjectCategory{
		"":                                         EjectOther,
		"PR was manually ejected by operator":      EjectManual,
		"branch has merge conflict":                EjectConflict,
		"CI verification timed out after 40m":      EjectCITimeout,
		"required CI checks did not appear":        EjectCIMissing,
		"new commit pushed while PR was active":    EjectActivePush,
		"failed to update branch with main":        EjectUpdateFailed,
		"merge rejected by branch protection rule": EjectMergeRejected,
		"check ci/test concluded with failure":     EjectCIFailed,
		"unexpected upstream condition":            EjectOther,
	}
	for input, want := range cases {
		if got := ClassifyEjectReason(input); got != want {
			t.Errorf("ClassifyEjectReason(%q) = %q, want %q", input, got, want)
		}
	}
}

func testTimingsOrderingAndAuthMode(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	item := QueueItem{
		EnqueuedAt:  t0,
		PromotedAt:  t0.Add(30 * time.Second),
		CIStartedAt: t0.Add(45 * time.Second),
		CompletedAt: t0.Add(165 * time.Second),
	}
	if v := item.WaitTimeSec(); v == nil || *v != 30 {
		t.Fatalf("WaitTimeSec = %v, want 30", v)
	}
	if v := item.CITimeSec(); v == nil || *v != 120 {
		t.Fatalf("CITimeSec = %v, want 120", v)
	}
	if v := item.LeadTimeSec(); v == nil || *v != 165 {
		t.Fatalf("LeadTimeSec = %v, want 165", v)
	}
	// Missing or inverted timestamps return nil.
	inverted := QueueItem{EnqueuedAt: t0, PromotedAt: t0.Add(-5 * time.Second)}
	if inverted.WaitTimeSec() != nil || inverted.LeadTimeSec() != nil || inverted.CITimeSec() != nil {
		t.Fatalf("expected nil durations for missing/inverted timestamps")
	}

	// PriorityLess deterministic tie-breaking.
	a := QueueItem{PriorityWeight: 10, EnqueuedAt: t0, PRNumber: 2}
	b := QueueItem{PriorityWeight: 20, EnqueuedAt: t0.Add(-time.Minute), PRNumber: 1}
	c := QueueItem{PriorityWeight: 10, EnqueuedAt: t0, PRNumber: 5}
	if !PriorityLess(a, b) || PriorityLess(b, a) || !PriorityLess(a, c) {
		t.Fatalf("PriorityLess ordering mismatch")
	}

	// CLIAuthRequest.Mode
	if (CLIAuthRequest{FlowKind: "mcp_oauth"}).Mode() != "oauth_redirect" ||
		(CLIAuthRequest{LoopbackURI: "http://127.0.0.1:9999/cb"}).Mode() != "loopback" ||
		(CLIAuthRequest{}).Mode() != "device" {
		t.Fatalf("CLIAuthRequest.Mode mismatch")
	}
}
