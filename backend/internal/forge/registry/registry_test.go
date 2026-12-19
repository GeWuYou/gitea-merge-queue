package registry

import (
	"testing"

	"github.com/GeWuYou/mergerail/internal/forge"
)

func TestNewClientSupportsGiteaAndForgejo(t *testing.T) {
	for _, ft := range []string{"", "gitea", "GITEA", "forgejo", "Forgejo"} {
		cli, err := NewClient(ft, "https://forge.example.com", "tok", nil)
		if err != nil {
			t.Fatalf("NewClient(%q) unexpected error: %v", ft, err)
		}
		if cli == nil {
			t.Fatalf("NewClient(%q) returned nil client", ft)
		}
	}
	if _, err := NewClient("bitbucket", "https://forge.example.com", "tok", nil); err == nil {
		t.Fatal("expected error for unsupported forge type")
	}
	if got := forge.DisplayName("forgejo"); got != "Forgejo" {
		t.Fatalf("expected Forgejo, got %q", got)
	}
	if got := forge.DisplayName("gitea"); got != "Gitea" {
		t.Fatalf("expected Gitea, got %q", got)
	}
}
