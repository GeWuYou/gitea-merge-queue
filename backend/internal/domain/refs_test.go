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
	if !IsActiveCandidateKind(CandidateKindBatch) || !IsActiveCandidateKind(CandidateKindTrain) || !IsActiveCandidateKind(CandidateKindSingle) {
		t.Fatal("expected batch, train, single to be active candidate kinds")
	}
	if IsActiveCandidateKind(CandidateKindBisect) || IsActiveCandidateKind(CandidateKindRollback) {
		t.Fatal("expected bisect and rollback to remain reserved")
	}

	frozen := FrozenIdentifiers()
	if len(frozen) != 2 || frozen[0].Identifier != "mq-batch-" || frozen[1].Identifier != "mq:batch" {
		t.Fatalf("unexpected frozen identifiers: %+v", frozen)
	}
}

func TestFormatAndParseRef(t *testing.T) {
	ref, err := FormatRef(RefSpaceCandidate, "11")
	if err != nil || ref != "B-11" {
		t.Fatalf("FormatRef(B, 11) = (%q, %v)", ref, err)
	}
	space, id, err := ParseRef(ref)
	if err != nil || space != RefSpaceCandidate || id != "11" {
		t.Fatalf("ParseRef(B-11) = (%q, %q, %v)", space, id, err)
	}

	uuidRefID := "0195b4e2-3d9a-7000-8000-000000000011"
	uuidRef, err := FormatRef(RefSpaceCandidate, uuidRefID)
	if err != nil || uuidRef != "B-"+uuidRefID {
		t.Fatalf("FormatRef(B, uuid) = (%q, %v)", uuidRef, err)
	}
	space, id, err = ParseRef(uuidRef)
	if err != nil || space != RefSpaceCandidate || id != uuidRefID {
		t.Fatalf("ParseRef(B-uuid) = (%q, %q, %v)", space, id, err)
	}

	aRef, err := FormatRef(RefSpaceAttempt, "42")
	if err != nil || aRef != "A-42" {
		t.Fatalf("FormatRef(A, 42) = (%q, %v)", aRef, err)
	}
	space, id, err = ParseRef(aRef)
	if err != nil || space != RefSpaceAttempt || id != "42" {
		t.Fatalf("ParseRef(A-42) = (%q, %q, %v)", space, id, err)
	}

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
	if _, err := FormatRef(RefSpaceCandidate, ""); err == nil {
		t.Error("expected empty id to fail FormatRef")
	}
	if _, err := FormatRef(RefSpaceCandidate, "0"); err == nil {
		t.Error("expected zero id to fail FormatRef")
	}
}
