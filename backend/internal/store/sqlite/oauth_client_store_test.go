package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

func TestOAuthClientStoreCRUDAndPrune(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	base := time.Now().UTC().Add(-48 * time.Hour)
	c1, err := st.CreateOAuthClient(ctx, domain.OAuthClient{
		ClientID:                "mr_mcp_old",
		ClientName:              "Old Client",
		RedirectURIs:            []string{"http://127.0.0.1:4321/callback"},
		TokenEndpointAuthMethod: "none",
		CreatedAt:               base,
		LastUsedAt:              base,
	})
	if err != nil {
		t.Fatalf("create c1: %v", err)
	}
	if c1.ClientID != "mr_mcp_old" {
		t.Fatalf("unexpected client id: %s", c1.ClientID)
	}

	c2, err := st.CreateOAuthClient(ctx, domain.OAuthClient{
		ClientID:     "mr_mcp_new",
		ClientName:   "Cursor",
		RedirectURIs: []string{"cursor://anysphere.cursor-retrieval/oauth/callback"},
	})
	if err != nil {
		t.Fatalf("create c2: %v", err)
	}

	got, err := st.GetOAuthClientByID(ctx, c2.ClientID)
	if err != nil || got == nil {
		t.Fatalf("get c2: got=%+v err=%v", got, err)
	}
	if got.ClientName != "Cursor" || len(got.RedirectURIs) != 1 || got.TokenEndpointAuthMethod != "none" {
		t.Fatalf("unexpected client payload: %+v", got)
	}

	if err := st.TouchOAuthClient(ctx, c2.ClientID, time.Now().UTC()); err != nil {
		t.Fatalf("touch c2: %v", err)
	}
	if err := st.PruneOAuthClients(ctx, time.Now().UTC().Add(-24*time.Hour), 10); err != nil {
		t.Fatalf("prune: %v", err)
	}
	oldAfter, err := st.GetOAuthClientByID(ctx, c1.ClientID)
	if err != nil || oldAfter != nil {
		t.Fatalf("expected c1 pruned, got=%+v err=%v", oldAfter, err)
	}
	newAfter, err := st.GetOAuthClientByID(ctx, c2.ClientID)
	if err != nil || newAfter == nil {
		t.Fatalf("expected c2 retained, got=%+v err=%v", newAfter, err)
	}
}

func TestPruneOAuthClientsPrefersEvictingUnusedOverActiveClients(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	now := time.Now().UTC()
	// Legitimate client registered earlier with an active/recent CLI auth request.
	legit, err := st.CreateOAuthClient(ctx, domain.OAuthClient{
		ClientID:     "mr_mcp_legit",
		ClientName:   "Cursor",
		RedirectURIs: []string{"cursor://anysphere.cursor-mcp/oauth/callback"},
		CreatedAt:    now.Add(-48 * time.Hour),
		LastUsedAt:   now.Add(-48 * time.Hour),
	})
	if err != nil {
		t.Fatalf("create legit: %v", err)
	}
	if _, err := st.CreateCLIAuthRequest(ctx, domain.CLIAuthRequest{
		ID:             "0195b4e2-3d9a-7000-8000-000000000901",
		UserCode:       "ABCD-1234",
		DeviceCodeHash: "dev-hash-1",
		CodeChallenge:  "challenge-1",
		LoopbackURI:    "cursor://anysphere.cursor-mcp/oauth/callback",
		FlowKind:       "mcp_oauth",
		OAuthClientID:  legit.ClientID,
		ClientName:     legit.ClientName,
		Status:         domain.CLIAuthStatusPending,
		ExpiresAt:      now.Add(10 * time.Minute),
		CreatedAt:      now.Add(-1 * time.Minute),
	}); err != nil {
		t.Fatalf("create cli auth request: %v", err)
	}

	// Attacker floods newer unused DCR clients (zero cli_auth_requests).
	for i, id := range []string{"mr_mcp_flood_1", "mr_mcp_flood_2", "mr_mcp_flood_3"} {
		if _, err := st.CreateOAuthClient(ctx, domain.OAuthClient{
			ClientID:     id,
			ClientName:   "Flood",
			RedirectURIs: []string{"http://127.0.0.1:43210/cb"},
			CreatedAt:    now.Add(-time.Duration(3-i) * time.Minute),
			LastUsedAt:   now.Add(-time.Duration(3-i) * time.Minute),
		}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}

	// Cap at 2 clients: legit (with active auth request) MUST survive while older unused flood clients are evicted first.
	if err := st.PruneOAuthClients(ctx, now.Add(-90*24*time.Hour), 2); err != nil {
		t.Fatalf("PruneOAuthClients: %v", err)
	}

	gotLegit, err := st.GetOAuthClientByID(ctx, legit.ClientID)
	if err != nil || gotLegit == nil {
		t.Fatalf("active legit client must not be evicted by unused DCR flood, got=%+v err=%v", gotLegit, err)
	}
	gotFlood1, _ := st.GetOAuthClientByID(ctx, "mr_mcp_flood_1")
	gotFlood2, _ := st.GetOAuthClientByID(ctx, "mr_mcp_flood_2")
	gotFlood3, _ := st.GetOAuthClientByID(ctx, "mr_mcp_flood_3")
	if gotFlood1 != nil || gotFlood2 != nil || gotFlood3 == nil {
		t.Fatalf("expected only newest unused client retained alongside legit, got flood1=%v flood2=%v flood3=%v", gotFlood1, gotFlood2, gotFlood3)
	}
}
