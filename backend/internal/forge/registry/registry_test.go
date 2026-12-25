package registry

import (
	"testing"

	"github.com/GeWuYou/mergerail/internal/forge"
)

func TestNewClientSupportsAllFourProviders(t *testing.T) {
	cases := []struct {
		input           string
		wantProvider    string
		wantVerifiedFF  bool
		wantPRRefFormat string
		wantAuthUser    string
		wantDisplayName string
	}{
		{"", forge.TypeGitea, true, "refs/pull/%d/head", "x-access-token", "Gitea"},
		{"gitea", forge.TypeGitea, true, "refs/pull/%d/head", "x-access-token", "Gitea"},
		{"GITEA", forge.TypeGitea, true, "refs/pull/%d/head", "x-access-token", "Gitea"},
		{"forgejo", forge.TypeForgejo, true, "refs/pull/%d/head", "x-access-token", "Forgejo"},
		{"Forgejo", forge.TypeForgejo, true, "refs/pull/%d/head", "x-access-token", "Forgejo"},
		{"github", forge.TypeGitHub, false, "refs/pull/%d/head", "x-access-token", "GitHub"},
		{"GitHub", forge.TypeGitHub, false, "refs/pull/%d/head", "x-access-token", "GitHub"},
		{"gitlab", forge.TypeGitLab, false, "refs/merge-requests/%d/head", "oauth2", "GitLab"},
		{"GitLab", forge.TypeGitLab, false, "refs/merge-requests/%d/head", "oauth2", "GitLab"},
	}
	for _, tc := range cases {
		cli, err := NewClient(tc.input, "https://forge.example.com", "tok", nil)
		if err != nil {
			t.Fatalf("NewClient(%q) unexpected error: %v", tc.input, err)
		}
		if cli == nil {
			t.Fatalf("NewClient(%q) returned nil client", tc.input)
		}
		caps := forge.CapabilitiesOf(cli, tc.input)
		if caps.ProviderType != tc.wantProvider || caps.SupportsVerifiedFF != tc.wantVerifiedFF ||
			caps.PRRefFormat != tc.wantPRRefFormat || caps.GitAuthUsername != tc.wantAuthUser {
			t.Fatalf("NewClient(%q) capabilities=%+v, want provider=%s ff=%v ref=%s user=%s",
				tc.input, caps, tc.wantProvider, tc.wantVerifiedFF, tc.wantPRRefFormat, tc.wantAuthUser)
		}
		if got := forge.DisplayName(tc.wantProvider); got != tc.wantDisplayName {
			t.Fatalf("DisplayName(%q)=%q, want %q", tc.wantProvider, got, tc.wantDisplayName)
		}
	}

	if _, err := NewClient("bitbucket", "https://forge.example.com", "tok", nil); err == nil {
		t.Fatal("expected error for unsupported forge type")
	}
}
