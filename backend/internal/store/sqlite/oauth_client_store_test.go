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
