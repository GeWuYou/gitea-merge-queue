package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

func TestMigration016_SeedsSystemRolesAndBackfillsLegacyUsers(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy-pre-016.db")
	seedPre016LegacyUsersDB(ctx, t, dbPath)

	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open post-016: %v", err)
	}
	defer func() { _ = st.Close() }()

	roles, err := st.ListRoles(ctx)
	if err != nil {
		t.Fatalf("ListRoles: %v", err)
	}
	assertSeededSystemRoles(t, roles)

	users, err := st.ListUsers(ctx)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	assertBackfilledLegacyUserRoleIDs(t, users)
}

func seedPre016LegacyUsersDB(ctx context.Context, t *testing.T, dbPath string) {
	t.Helper()
	preDB, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatalf("open pre-016 db: %v", err)
	}
	defer func() { _ = preDB.Close() }()

	preStore := &Store{db: preDB, dbPath: dbPath}
	if _, err := preDB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatalf("read migrations dir: %v", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".sql") || ent.Name() >= "016_" {
			continue
		}
		if err := preStore.applyMigrationVersion(ctx, ent.Name()); err != nil {
			t.Fatalf("apply pre-016 migration %s: %v", ent.Name(), err)
		}
	}

	now := formatTime(time.Now().UTC())
	for _, u := range []struct{ username, role string }{
		{"legacy-admin", "admin"},
		{"legacy-op", "operator"},
		{"legacy-viewer", "viewer"},
		{"legacy-unknown", "retired_role"},
	} {
		id, idErr := businessid.New()
		if idErr != nil {
			t.Fatalf("businessid.New: %v", idErr)
		}
		if _, err := preDB.ExecContext(ctx, `
			INSERT INTO users (id, username, display_name, avatar_url, email, source, external_id, role, disabled, created_at, updated_at, last_login_at)
			VALUES (?, ?, ?, '', '', 'gitea_oauth', ?, ?, 0, ?, ?, '')`,
			id, u.username, u.username, u.username, u.role, now, now); err != nil {
			t.Fatalf("insert pre-016 user %s: %v", u.username, err)
		}
	}
}

func assertSeededSystemRoles(t *testing.T, roles []domain.RoleRecord) {
	t.Helper()
	if len(roles) != 3 {
		t.Fatalf("expected 3 seeded system roles, got %d", len(roles))
	}
	wantRoles := []struct {
		id    string
		slug  string
		rank  int
		perms int
		users int
	}{
		{domain.SystemRoleViewerID, "viewer", 10, 6, 2},
		{domain.SystemRoleOperatorID, "operator", 20, 8, 1},
		{domain.SystemRoleAdminID, "admin", 30, 11, 1},
	}
	for i, w := range wantRoles {
		got := roles[i]
		if got.ID != w.id || got.Slug != w.slug || !got.IsSystem || got.Rank != w.rank || len(got.Permissions) != w.perms || got.UserCount != w.users {
			t.Fatalf("role[%d] = %+v, want id=%s slug=%s rank=%d perms=%d users=%d", i, got, w.id, w.slug, w.rank, w.perms, w.users)
		}
	}
}

func assertBackfilledLegacyUserRoleIDs(t *testing.T, users []domain.User) {
	t.Helper()
	byName := make(map[string]domain.User, len(users))
	for _, u := range users {
		byName[u.Username] = u
	}
	want := map[string]string{
		"legacy-admin":   domain.SystemRoleAdminID,
		"legacy-op":      domain.SystemRoleOperatorID,
		"legacy-viewer":  domain.SystemRoleViewerID,
		"legacy-unknown": domain.SystemRoleViewerID,
	}
	for username, wantID := range want {
		if byName[username].RoleID != wantID {
			t.Fatalf("%s role_id = %q, want %s", username, byName[username].RoleID, wantID)
		}
	}
}

func TestRBACStoreRoleAndUserLifecycleInvariants(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "rbac.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	custom := mustCreateCustomRoleStore(ctx, t, st)
	assertSystemRoleProtectionsStore(ctx, t, st)
	alice := mustCreateAndLinkManualUserStore(ctx, t, st, custom.ID)
	assertCustomRoleRenameAndPermissionsStore(ctx, t, st, custom.ID, alice.ID)
	assertLastAdminDeleteAndCleanupStore(ctx, t, st, custom.ID, alice.ID)
}

func mustCreateCustomRoleStore(ctx context.Context, t *testing.T, st *Store) domain.RoleRecord {
	t.Helper()
	custom, err := st.CreateRole(ctx, domain.RoleRecord{
		Slug:        "release-manager",
		Name:        "Release Manager",
		Description: "Can tune policies and operate queues",
		Rank:        25,
	}, []string{"dashboard.read", "policies.read", "policies.write"})
	if err != nil || custom.IsSystem || len(custom.Permissions) != 3 {
		t.Fatalf("CreateRole: got %+v err=%v", custom, err)
	}
	if _, err := st.CreateRole(ctx, domain.RoleRecord{Slug: "RELEASE-MANAGER", Name: "Dup"}, nil); !errors.Is(err, domain.ErrRoleAlreadyExists) {
		t.Fatalf("expected ErrRoleAlreadyExists, got %v", err)
	}
	return custom
}

func assertSystemRoleProtectionsStore(ctx context.Context, t *testing.T, st *Store) {
	t.Helper()
	if err := st.DeleteRole(ctx, domain.SystemRoleViewerID); !errors.Is(err, domain.ErrSystemRoleProtected) {
		t.Fatalf("DeleteRole system: expected ErrSystemRoleProtected, got %v", err)
	}
	if _, err := st.UpdateRole(ctx, domain.RoleRecord{ID: domain.SystemRoleViewerID, Slug: "observer", Name: "Viewer", Rank: 10}); !errors.Is(err, domain.ErrSystemRoleProtected) {
		t.Fatalf("UpdateRole system slug: expected ErrSystemRoleProtected, got %v", err)
	}
	if _, err := st.SetRolePermissions(ctx, domain.SystemRoleAdminID, []string{"dashboard.read"}); !errors.Is(err, domain.ErrAdminLockout) {
		t.Fatalf("SetRolePermissions admin without users.manage: expected ErrAdminLockout, got %v", err)
	}
}

func mustCreateAndLinkManualUserStore(ctx context.Context, t *testing.T, st *Store, customRoleID string) domain.User {
	t.Helper()
	alice, err := st.CreateUser(ctx, domain.User{
		Username:    "alice",
		DisplayName: "Alice",
		Email:       "alice@example.com",
		Role:        "release-manager",
	})
	if err != nil || alice.Role != "release-manager" || alice.RoleID != customRoleID || alice.Source != "manual" {
		t.Fatalf("CreateUser: got %+v err=%v", alice, err)
	}
	if _, err := st.CreateUser(ctx, domain.User{Username: "ALICE", Role: "viewer"}); !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Fatalf("duplicate CreateUser: expected ErrUserAlreadyExists, got %v", err)
	}
	linked, err := st.UpsertUserByExternal(ctx, domain.User{
		Username:    "alice",
		DisplayName: "Alice OAuth",
		Source:      "gitea_oauth",
		ExternalID:  "42",
	}, "viewer")
	if err != nil || linked.ID != alice.ID || linked.Role != "release-manager" || linked.RoleID != customRoleID || linked.Source != "gitea_oauth" {
		t.Fatalf("UpsertUserByExternal manual link: got %+v err=%v", linked, err)
	}
	return linked
}

func assertCustomRoleRenameAndPermissionsStore(ctx context.Context, t *testing.T, st *Store, customRoleID, aliceID string) {
	t.Helper()
	if err := st.DeleteRole(ctx, customRoleID); !errors.Is(err, domain.ErrRoleInUse) {
		t.Fatalf("DeleteRole in use: expected ErrRoleInUse, got %v", err)
	}
	renamed, err := st.UpdateRole(ctx, domain.RoleRecord{
		ID:          customRoleID,
		Slug:        "release-ops",
		Name:        "Release Ops",
		Description: "Updated",
		Rank:        22,
	})
	if err != nil || renamed.Slug != "release-ops" {
		t.Fatalf("UpdateRole rename: got %+v err=%v", renamed, err)
	}
	reloaded, err := st.GetUserByID(ctx, aliceID)
	if err != nil || reloaded == nil || reloaded.Role != "release-ops" || reloaded.RoleID != customRoleID {
		t.Fatalf("expected users.role sync after slug rename: %+v err=%v", reloaded, err)
	}
	if _, err := st.SetRolePermissions(ctx, customRoleID, []string{"dashboard.read", "queues.operate"}); err != nil {
		t.Fatalf("SetRolePermissions: %v", err)
	}
	gotPerms, err := st.GetRolePermissionsBySlug(ctx, "release-ops")
	if err != nil || !slices.Equal(gotPerms, []string{"dashboard.read", "queues.operate"}) {
		t.Fatalf("GetRolePermissionsBySlug = %v err=%v", gotPerms, err)
	}
}

func assertLastAdminDeleteAndCleanupStore(ctx context.Context, t *testing.T, st *Store, customRoleID, aliceID string) {
	t.Helper()
	admin1, err := st.EnsureBreakGlassUser(ctx)
	if err != nil {
		t.Fatalf("EnsureBreakGlassUser: %v", err)
	}
	if err := st.DeleteUser(ctx, admin1.ID); !errors.Is(err, domain.ErrLastAdmin) {
		t.Fatalf("DeleteUser last admin: expected ErrLastAdmin, got %v", err)
	}
	if _, err := st.UpdateUserRoleAndStatus(ctx, aliceID, "admin", false); err != nil {
		t.Fatalf("promote alice: %v", err)
	}
	cliReq, err := st.CreateCLIAuthRequest(ctx, domain.CLIAuthRequest{
		UserCode:       "ABCD-1234",
		DeviceCodeHash: "dev-hash-1",
		CodeChallenge:  "chal-1",
		ClientName:     "test-cli",
		Status:         domain.CLIAuthStatusPending,
		ExpiresAt:      time.Now().UTC().Add(time.Hour),
		CreatedAt:      time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("CreateCLIAuthRequest: %v", err)
	}
	if _, err := st.ApproveCLIAuthRequest(ctx, cliReq.ID, aliceID, "admin", nil, 7, "code-hash", time.Now().UTC().Add(time.Minute)); err != nil {
		t.Fatalf("ApproveCLIAuthRequest: %v", err)
	}
	if err := st.DeleteUser(ctx, aliceID); err != nil {
		t.Fatalf("DeleteUser alice with approved cli_auth_request: %v", err)
	}
	if err := st.DeleteRole(ctx, customRoleID); err != nil {
		t.Fatalf("DeleteRole after reassign/delete: %v", err)
	}
}
