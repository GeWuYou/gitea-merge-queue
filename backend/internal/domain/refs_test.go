package domain

import (
	"regexp"
	"testing"
)

func TestRefRegistryInvariants(t *testing.T) {
	prefixRe := regexp.MustCompile(`^[A-Z]{1,3}$`)
	exampleRe := regexp.MustCompile(`^[A-Z]{1,3}-[1-9][0-9]*$`)

	entries := RefRegistry()
	if len(entries) < 7 {
		t.Fatalf("expected full ref registry, got %d entries", len(entries))
	}
	seenPrefix := make(map[RefSpace]bool, len(entries))
	seenEntity := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !prefixRe.MatchString(string(e.Prefix)) {
			t.Errorf("invalid prefix format %q", e.Prefix)
		}
		if !exampleRe.MatchString(e.Example) {
			t.Errorf("invalid example %q for prefix %q", e.Example, e.Prefix)
		}
		if seenPrefix[e.Prefix] {
			t.Errorf("duplicate prefix %q", e.Prefix)
		}
		seenPrefix[e.Prefix] = true
		if seenEntity[e.Entity] {
			t.Errorf("duplicate entity %q", e.Entity)
		}
		seenEntity[e.Entity] = true
	}

	kinds := CandidateKindRegistry()
	seenKind := make(map[CandidateKind]bool, len(kinds))
	for _, k := range kinds {
		if seenKind[k.Kind] {
			t.Errorf("duplicate candidate kind %q", k.Kind)
		}
		seenKind[k.Kind] = true
	}
	if !IsActiveCandidateKind(CandidateKindBatch) || !IsActiveCandidateKind(CandidateKindTrain) || !IsActiveCandidateKind(CandidateKindSingle) ||
		!IsActiveCandidateKind(CandidateKindBisect) || !IsActiveCandidateKind(CandidateKindPriority) {
		t.Fatal("expected batch, train, single, bisect, priority to be active candidate kinds")
	}
	if IsActiveCandidateKind(CandidateKindRollback) {
		t.Fatal("expected rollback to remain reserved")
	}

	frozen := FrozenIdentifiers()
	if len(frozen) != 2 || frozen[0].Identifier != "mq-batch-" || frozen[1].Identifier != "mq:batch" {
		t.Fatalf("unexpected frozen identifiers: %+v", frozen)
	}
}

func TestFormatAndParseRef(t *testing.T) {
	assertRefRoundTrip(t, RefSpaceCandidate, "11", "B-11")
	uuidRefID := "0195b4e2-3d9a-7000-8000-000000000011"
	assertRefRoundTrip(t, RefSpaceCandidate, uuidRefID, "B-"+uuidRefID)
	assertRefRoundTrip(t, RefSpaceAttempt, "42", "A-42")

	// Reserved prefixes must be rejected by both FormatRef and ParseRef.
	for _, reserved := range []RefSpace{RefSpaceQueueItem, RefSpaceEvent, RefSpaceRollback, RefSpacePool, RefSpacePolicySnap} {
		if _, err := FormatRef(reserved, "1"); err == nil {
			t.Errorf("expected FormatRef(%q, 1) to reject reserved prefix", reserved)
		}
		if _, _, err := ParseRef(string(reserved) + "-1"); err == nil {
			t.Errorf("expected ParseRef(%q-1) to reject reserved prefix", reserved)
		}
	}

	for _, bad := range []string{"", "#11", "B-0", "b-11", "Z-9", "B-abc", "BATCH-1"} {
		if _, _, err := ParseRef(bad); err == nil {
			t.Errorf("expected ParseRef(%q) to fail", bad)
		}
	}
	for _, badID := range []string{"", "0"} {
		if _, err := FormatRef(RefSpaceCandidate, badID); err == nil {
			t.Errorf("expected id %q to fail FormatRef", badID)
		}
	}
}

func assertRefRoundTrip(t *testing.T, wantSpace RefSpace, wantID, wantRef string) {
	t.Helper()
	ref, err := FormatRef(wantSpace, wantID)
	if err != nil || ref != wantRef {
		t.Fatalf("FormatRef(%q, %q) = (%q, %v), want %q", wantSpace, wantID, ref, err, wantRef)
	}
	space, id, err := ParseRef(ref)
	if err != nil || space != wantSpace || id != wantID {
		t.Fatalf("ParseRef(%q) = (%q, %q, %v), want (%q, %q)", ref, space, id, err, wantSpace, wantID)
	}
}
