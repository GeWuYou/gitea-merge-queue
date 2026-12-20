package diagnosticid

import (
	"context"
	"testing"
)

func TestDiagnosticIDGenerationAndContext(t *testing.T) {
	id, err := New()
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	if !Valid(id) {
		t.Fatalf("expected generated id %q to be valid", id)
	}
	if Valid("forged-id") {
		t.Fatal("expected non-UUIDv7 to be rejected")
	}

	if got := FromContext(context.Background()); got != "" {
		t.Fatalf("expected empty id from fresh context, got %q", got)
	}
	if got := FromContext(nil); got != "" { //nolint:staticcheck // intentionally verifies nil-safety
		t.Fatalf("expected empty id from nil context, got %q", got)
	}

	ctx := WithContext(context.Background(), id)
	if got := FromContext(ctx); got != id {
		t.Fatalf("expected %q from context, got %q", id, got)
	}
}
