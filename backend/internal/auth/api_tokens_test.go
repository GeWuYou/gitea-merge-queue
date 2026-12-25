package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store/sqlite"
	"github.com/gin-gonic/gin"
)

func TestActorAllowsRepo(t *testing.T) {
	unrestricted := Actor{Username: "admin"}
	if !unrestricted.AllowsRepo("acme/app") || !unrestricted.AllowsRepo("other/svc") {
		t.Fatal("empty AllowedRepos should allow all repositories")
	}

	scoped := Actor{Username: "ci", AllowedRepos: []string{"acme/*", "org/specific"}}
	if !scoped.AllowsRepo("acme/app") || !scoped.AllowsRepo("ACME/Service") || !scoped.AllowsRepo("org/specific") {
		t.Fatal("scoped actor should allow matching repos")
	}
	if scoped.AllowsRepo("other/app") || scoped.AllowsRepo("org/other") {
		t.Fatal("scoped actor must reject non-matching repos")
	}
}

func authenticateBearerForTest(svc *Service, secret string) (*Actor, error) {
	rec := httptest.NewRecorder()
	gc, _ := gin.CreateTestContext(rec)
	gc.Request = httptest.NewRequest(http.MethodGet, "https://mq.example.com/api/v1/queues", nil)
	gc.Request.Header.Set("Authorization", "Bearer "+secret)
	return svc.AuthenticateRequest(gc)
}

func TestScopedAPITokenAndRotation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "scoped_rotate.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	svc, err := NewService(ctx, st, Options{AdminToken: "admin-secret"})
	if err != nil {
		t.Fatal(err)
	}
	svc.now = func() time.Time { return now }

	alice, bob, admin := seedTokenTestActors(ctx, t, st)

	// Invalid glob rejected.
	if _, _, err := svc.CreateScopedAPIToken(ctx, alice, "bad-glob", RoleOperator, nil, []string{"acme/["}, 7); !errors.Is(err, domain.ErrInvalidPolicy) {
		t.Fatalf("expected ErrInvalidPolicy for malformed glob, got %v", err)
	}

	tok, plain, err := svc.CreateScopedAPIToken(ctx, alice, "deploy-bot", RoleOperator, []string{"queues.operate"}, []string{"acme/*", "ACME/*", "org/core"}, 30)
	if err != nil {
		t.Fatalf("CreateScopedAPIToken: %v", err)
	}
	wantRepos := []string{"acme/*", "org/core"}
	if !reflect.DeepEqual(tok.AllowedRepos, wantRepos) {
		t.Fatalf("expected deduplicated allowed_repos %v, got %v", wantRepos, tok.AllowedRepos)
	}

	actor, err := authenticateBearerForTest(svc, plain)
	if err != nil {
		t.Fatalf("AuthenticateRequest with scoped token: %v", err)
	}
	if !actor.AllowsRepo("acme/api") || !actor.AllowsRepo("org/core") || actor.AllowsRepo("other/repo") {
		t.Fatalf("unexpected actor repo scoping: %+v", actor.AllowedRepos)
	}

	assertRotationGuards(ctx, t, svc, bob, *actor, tok.ID)

	now = now.Add(5 * 24 * time.Hour)
	rotated, newPlain := assertOwnerRotation(ctx, t, svc, alice, tok, plain, wantRepos, now)

	// Admin with CapUsersManage CAN rotate Alice's active token.
	adminRotated, adminPlain, err := svc.RotateAPIToken(ctx, admin, rotated.ID)
	if err != nil {
		t.Fatalf("expected admin to rotate another user's token: %v", err)
	}
	if adminRotated.UserID != alice.UserID || !strings.HasPrefix(adminPlain, APITokenPrefix) || adminPlain == newPlain {
		t.Fatalf("expected rotated token to stay owned by alice with fresh secret, got %+v", adminRotated)
	}
}

func seedTokenTestActors(ctx context.Context, t *testing.T, st *sqlite.Store) (alice, bob, admin Actor) {
	t.Helper()
	aliceUser, err := st.CreateUser(ctx, domain.User{Username: "alice", Role: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	bobUser, err := st.CreateUser(ctx, domain.User{Username: "bob", Role: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	adminUser, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	alice = Actor{UserID: aliceUser.ID, Username: aliceUser.Username, Role: RoleOperator, AuthMethod: "jwt", SessionKind: "web", Capabilities: CapabilitiesForRole(RoleOperator)}
	bob = Actor{UserID: bobUser.ID, Username: bobUser.Username, Role: RoleOperator, AuthMethod: "jwt", SessionKind: "web", Capabilities: CapabilitiesForRole(RoleOperator)}
	admin = Actor{UserID: adminUser.ID, Username: adminUser.Username, Role: RoleAdmin, AuthMethod: "jwt", SessionKind: "web", Capabilities: CapabilitiesForRole(RoleAdmin)}
	return alice, bob, admin
}

func assertRotationGuards(ctx context.Context, t *testing.T, svc *Service, bob, apiActor Actor, tokenID string) {
	t.Helper()
	if _, _, err := svc.RotateAPIToken(ctx, bob, tokenID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when non-owner rotates token, got %v", err)
	}
	if _, _, err := svc.RotateAPIToken(ctx, apiActor, tokenID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for api_token rotating token, got %v", err)
	}
}

func assertOwnerRotation(
	ctx context.Context,
	t *testing.T,
	svc *Service,
	owner Actor,
	oldTok domain.APIToken,
	oldPlain string,
	wantRepos []string,
	now time.Time,
) (domain.APIToken, string) {
	t.Helper()
	rotated, newPlain, err := svc.RotateAPIToken(ctx, owner, oldTok.ID)
	if err != nil {
		t.Fatalf("RotateAPIToken by owner: %v", err)
	}
	if rotated.ID == oldTok.ID || newPlain == oldPlain || !strings.HasPrefix(newPlain, APITokenPrefix) {
		t.Fatalf("expected distinct new mrk_ token on rotation, old=%s new=%s", oldTok.ID, rotated.ID)
	}
	if rotated.Name != oldTok.Name || rotated.Role != oldTok.Role || !reflect.DeepEqual(rotated.Scopes, oldTok.Scopes) || !reflect.DeepEqual(rotated.AllowedRepos, wantRepos) {
		t.Fatalf("rotated token did not inherit metadata: %+v", rotated)
	}
	wantExp := now.Add(30 * 24 * time.Hour)
	if rotated.ExpiresAt == nil || !rotated.ExpiresAt.Equal(wantExp) {
		t.Fatalf("expected rotated expiry %v, got %v", wantExp, rotated.ExpiresAt)
	}
	if _, err := authenticateBearerForTest(svc, oldPlain); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected old token revoked after rotation, got %v", err)
	}
	newActor, err := authenticateBearerForTest(svc, newPlain)
	if err != nil {
		t.Fatalf("expected new rotated token to authenticate, got %v", err)
	}
	if !newActor.AllowsRepo("acme/web") || newActor.AllowsRepo("evil/repo") {
		t.Fatalf("expected rotated token to retain allowed_repos, got %+v", newActor.AllowedRepos)
	}
	if _, _, err := svc.RotateAPIToken(ctx, owner, oldTok.ID); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict rotating revoked token, got %v", err)
	}
	return rotated, newPlain
}

func TestCLIAuthAllowedReposPropagationThroughExchangeAndRefresh(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "cli_repos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc, err := NewService(ctx, st, Options{AdminToken: "admin-secret"})
	if err != nil {
		t.Fatal(err)
	}
	adminUser, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	webAdmin := Actor{UserID: adminUser.ID, Username: adminUser.Username, Role: RoleAdmin, AuthMethod: "jwt", SessionKind: "web", Capabilities: CapabilitiesForRole(RoleAdmin)}

	verifier := strings.Repeat("v", 64)
	start, err := svc.StartCLIAuth(ctx, CLIAuthStartInput{
		ClientName:          "scoped-cli",
		Mode:                "device",
		CodeChallenge:       ComputePKCES256Challenge(verifier),
		CodeChallengeMethod: "S256",
	}, nil)
	if err != nil {
		t.Fatalf("StartCLIAuth: %v", err)
	}

	wantRepos := []string{"acme/frontend", "acme/backend"}
	if _, err := svc.ApproveCLIAuthRequestWithRepos(ctx, start.RequestID, webAdmin, RoleOperator, []string{"queues.read"}, wantRepos, 7); err != nil {
		t.Fatalf("ApproveCLIAuthRequestWithRepos: %v", err)
	}

	poll, err := svc.PollCLIAuth(ctx, start.DeviceCode, verifier, "mergerail-cli", "127.0.0.1")
	if err != nil || poll.Status != "approved" || poll.Token == nil {
		t.Fatalf("PollCLIAuth: status=%s err=%v", poll.Status, err)
	}
	if !reflect.DeepEqual(poll.Token.Actor.AllowedRepos, wantRepos) {
		t.Fatalf("expected exchanged CLI actor allowed_repos=%v, got %v", wantRepos, poll.Token.Actor.AllowedRepos)
	}

	// Authenticate with the issued CLI Access JWT -> reloads AllowedRepos from session family.
	rec := httptest.NewRecorder()
	gc, _ := gin.CreateTestContext(rec)
	gc.Request = httptest.NewRequest(http.MethodGet, "https://mq.example.com/api/v1/queues", nil)
	gc.Request.Header.Set("Authorization", "Bearer "+poll.Token.AccessToken)
	authed, err := svc.AuthenticateRequest(gc)
	if err != nil {
		t.Fatalf("AuthenticateRequest CLI JWT: %v", err)
	}
	if !authed.AllowsRepo("acme/frontend") || authed.AllowsRepo("acme/other") {
		t.Fatalf("unexpected CLI JWT repo scope: %+v", authed.AllowedRepos)
	}

	// Refresh preserves AllowedRepos across session rotation.
	refreshed, err := svc.RefreshCLI(ctx, poll.Token.RefreshToken, "mergerail-cli", "127.0.0.1")
	if err != nil {
		t.Fatalf("RefreshCLI: %v", err)
	}
	if !reflect.DeepEqual(refreshed.Actor.AllowedRepos, wantRepos) {
		t.Fatalf("expected refreshed CLI actor allowed_repos=%v, got %v", wantRepos, refreshed.Actor.AllowedRepos)
	}
}
