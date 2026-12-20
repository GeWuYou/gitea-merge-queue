package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func TestBackendPresentationSnapshotMatchesLiveCode(t *testing.T) {
	got, err := marshalSnapshot()
	if err != nil {
		t.Fatalf("marshalSnapshot: %v", err)
	}
	snapshotPath := filepath.Join("..", "..", "..", "frontend", "checks", "backend-presentation.json")
	want, err := os.ReadFile(snapshotPath) //nolint:gosec // G304: repository-owned golden fixture
	if err != nil {
		t.Fatalf("read %s: %v\nregenerate with: cd backend && go run ./cmd/i18n-snapshot -out ../frontend/checks/backend-presentation.json", snapshotPath, err)
	}
	if !bytes.Equal(bytes.TrimSpace(got), bytes.TrimSpace(want)) {
		t.Fatalf("backend-presentation.json is out of date with Go authorities.\nregenerate with: cd backend && go run ./cmd/i18n-snapshot -out ../frontend/checks/backend-presentation.json")
	}
}

func TestRuntimeMessageKeysAreSortedAndUnique(t *testing.T) {
	keys := domain.AllRuntimeMessageKeys()
	if len(keys) == 0 {
		t.Fatal("AllRuntimeMessageKeys must not be empty")
	}
	if !sort.StringsAreSorted(keys) {
		t.Fatal("AllRuntimeMessageKeys must be sorted alphabetically")
	}
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		if seen[k] {
			t.Fatalf("duplicate runtime message key %q", k)
		}
		seen[k] = true
	}
}
