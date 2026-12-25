package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
)

func TestPasskeyRPDerivationChallengesAndGuards(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "passkey_auth.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	svc, err := NewService(ctx, st, Options{
		AdminToken:     "admin-secret",
		PublicURL:      "https://mergerail.example.com",
		TrustedOrigins: []string{"https://console.example.com"},
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	if !svc.PasskeyEnabled() {
		t.Fatal("expected passkey enabled by default")
	}
	if svc.PasskeyAvailable(ctx) {
		t.Fatal("expected PasskeyAvailable=false before any passkey exists")
	}

	// RP derivation uses PublicURL hostname and merges TrustedOrigins.
	req := httptest.NewRequest(http.MethodPost, "https://mergerail.example.com/api/v1/auth/passkeys/login/begin", nil)
	req.Header.Set("Origin", "https://mergerail.example.com")
	rpID, origins, err := svc.resolveWebAuthnRP(req)
	if err != nil {
		t.Fatalf("resolveWebAuthnRP: %v", err)
	}
	if rpID != "mergerail.example.com" {
		t.Fatalf("expected rpID=mergerail.example.com, got %q", rpID)
	}
	if len(origins) < 2 {
		t.Fatalf("expected merged PublicURL and TrustedOrigins, got %v", origins)
	}

	user, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertNonInteractivePasskeyRegBlocked(ctx, t, svc, user, req)

	// Interactive user can begin registration and receives residentKey=required.
	webActor := Actor{UserID: user.ID, Username: user.Username, Role: RoleAdmin, AuthMethod: "jwt"}
	regID, regOpts, err := svc.BeginPasskeyRegistration(ctx, webActor, req)
	if err != nil || regID == "" {
		t.Fatalf("BeginPasskeyRegistration: id=%q err=%v", regID, err)
	}
	rawReg, _ := json.Marshal(regOpts)
	var regMap map[string]any
	if err := json.Unmarshal(rawReg, &regMap); err != nil {
		t.Fatal(err)
	}
	authSel, _ := regMap["authenticatorSelection"].(map[string]any)
	if authSel["residentKey"] != "required" {
		t.Fatalf("expected residentKey=required, got %+v", authSel)
	}

	// Challenge is strictly single-use: first Finish attempt consumes it even on invalid payload.
	if _, err := svc.FinishPasskeyRegistration(ctx, webActor, regID, "Laptop", []byte(`{}`)); err == nil {
		t.Fatal("expected invalid registration payload to fail")
	}
	if _, err := svc.FinishPasskeyRegistration(ctx, webActor, regID, "Laptop", []byte(`{}`)); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized on replayed challenge, got %v", err)
	}

	// Login challenge generation and expiry.
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	loginID, loginOpts, err := svc.BeginPasskeyLogin(req)
	if err != nil || loginID == "" || loginOpts == nil {
		t.Fatalf("BeginPasskeyLogin: id=%q err=%v", loginID, err)
	}
	svc.now = func() time.Time { return now.Add(passkeyChallengeTTL + time.Second) }
	if _, err := svc.FinishPasskeyLogin(ctx, loginID, []byte(`{}`), "TestUA", "127.0.0.1"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected expired login challenge rejected with ErrUnauthorized, got %v", err)
	}

	// Once a passkey is persisted for an active user, PasskeyAvailable flips true.
	if _, err := st.CreatePasskey(ctx, domain.PasskeyCredential{
		UserID:       user.ID,
		Username:     user.Username,
		Name:         "Primary Key",
		CredentialID: "cred-1",
		PublicKey:    []byte{9, 8, 7},
	}); err != nil {
		t.Fatal(err)
	}
	if !svc.PasskeyAvailable(ctx) {
		t.Fatal("expected PasskeyAvailable=true after storing active user passkey")
	}
}

func assertNonInteractivePasskeyRegBlocked(ctx context.Context, t *testing.T, svc *Service, user domain.User, req *http.Request) {
	t.Helper()
	for _, blocked := range []Actor{
		{UserID: user.ID, Username: user.Username, Role: RoleAdmin, AuthMethod: "api_token"},
		{UserID: user.ID, Username: user.Username, Role: RoleViewer, AuthMethod: "jwt", SessionKind: "cli"},
		{UserID: user.ID, Username: user.Username, Role: RoleViewer, AuthMethod: "jwt", SessionKind: "mcp"},
	} {
		if _, _, err := svc.BeginPasskeyRegistration(ctx, blocked, req); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("expected ErrForbidden for %s/%s passkey registration begin, got %v", blocked.AuthMethod, blocked.SessionKind, err)
		}
		if _, err := svc.FinishPasskeyRegistration(ctx, blocked, "ch-1", "Key", []byte(`{}`)); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("expected ErrForbidden for %s/%s passkey registration finish, got %v", blocked.AuthMethod, blocked.SessionKind, err)
		}
	}
}
