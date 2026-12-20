package businessid

import (
	"regexp"
	"testing"
)

func TestBusinessIDGenerationAndValidation(t *testing.T) {
	id, err := New()
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	if !Valid(id) {
		t.Fatalf("expected generated id %q to be valid", id)
	}
	if Valid("550e8400-e29b-41d4-a716-446655440000") {
		t.Fatal("expected UUIDv4 to be rejected")
	}
	if !regexp.MustCompile(Pattern).MatchString(id) {
		t.Fatalf("Pattern did not match generated id %q", id)
	}
	if !regexp.MustCompile(`^res:` + PatternBody + `$`).MatchString("res:" + id) {
		t.Fatalf("PatternBody failed to compose with prefix for %q", id)
	}
}
