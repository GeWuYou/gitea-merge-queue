package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

// --- System Secrets ---

// GetOrCreateSystemSecret returns an existing system secret for key or atomically generates and persists one.
func (s *Store) GetOrCreateSystemSecret(ctx context.Context, key string, generator func() (string, error)) (string, error) {
	var existing string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM system_secrets WHERE key = ?`, key).Scan(&existing)
	if err == nil && existing != "" {
		return existing, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	val, err := generator()
	if err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO system_secrets (key, value, created_at) VALUES (?, ?, ?)`,
		key, val, formatTime(time.Now().UTC()))
	if err != nil {
		return "", err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM system_secrets WHERE key = ?`, key).Scan(&existing); err != nil {
		return "", err
	}
	return existing, nil
}

// --- Users ---

// UpsertUserByExternal atomically creates or updates a user matched by external identity or source+username.
func (s *Store) UpsertUserByExternal(ctx context.Context, u domain.User, defaultRole string) (domain.User, error) {
	now := time.Now().UTC()
	if defaultRole == "" {
		defaultRole = "viewer"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var existingID string
	err = tx.QueryRowContext(ctx,
		`SELECT id FROM users WHERE (source = ? AND external_id != '' AND external_id = ?) OR (source IN (?, 'manual') AND lower(username) = lower(?)) LIMIT 1`,
		u.Source, u.ExternalID, u.Source, u.Username).Scan(&existingID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return domain.User{}, err
	}
	if existingID != "" {
		_, err = tx.ExecContext(ctx, `
			UPDATE users SET
				username = ?, display_name = ?, avatar_url = ?, email = ?,
				source = CASE WHEN source = 'manual' AND ? != '' THEN ? ELSE source END,
				external_id = CASE WHEN ? != '' THEN ? ELSE external_id END,
				updated_at = ?, last_login_at = ?
			WHERE id = ?`,
			u.Username, u.DisplayName, u.AvatarURL, u.Email,
			u.Source, u.Source,
			u.ExternalID, u.ExternalID,
			formatTime(now), formatTime(now), existingID)
		if err != nil {
			return domain.User{}, err
		}
		got, err := getUserByIDQuery(ctx, tx, existingID)
		if err != nil || got == nil {
			return domain.User{}, err
		}
		if err := tx.Commit(); err != nil {
			return domain.User{}, err
		}
		return *got, nil
	}

	role := u.Role
	if role == "" {
		role = defaultRole
	}
	roleID, canonicalRole, err := resolveRoleOrFallbackViewer(ctx, tx, role)
	if err != nil {
		return domain.User{}, err
	}
	newID, err := businessid.New()
	if err != nil {
		return domain.User{}, err
	}
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, avatar_url, email, source, external_id, role, role_id, disabled, created_at, updated_at, last_login_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
		newID, u.Username, u.DisplayName, u.AvatarURL, u.Email, u.Source, u.ExternalID, canonicalRole, roleID,
		formatTime(now), formatTime(now), formatTime(now)); err != nil {
		return domain.User{}, err
	}
	got, err := getUserByIDQuery(ctx, tx, newID)
	if err != nil || got == nil {
		return domain.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.User{}, err
	}
	return *got, nil
}

// EnsureBreakGlassUser returns the built-in break-glass admin user, creating or re-enabling it as needed.
func (s *Store) EnsureBreakGlassUser(ctx context.Context) (domain.User, error) {
	now := time.Now().UTC()
	adminRoleID, adminSlug, err := resolveRoleBySlug(ctx, s.db, "admin")
	if err != nil {
		if !errors.Is(err, domain.ErrRoleNotFound) {
			return domain.User{}, err
		}
		adminRoleID = domain.SystemRoleAdminID
		adminSlug = "admin"
	}
	var id string
	err = s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE source = 'break_glass' AND lower(username) = 'admin-token' LIMIT 1`).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return domain.User{}, err
	}
	if id != "" {
		_, _ = s.db.ExecContext(ctx, `UPDATE users SET role = ?, role_id = ?, disabled = 0, last_login_at = ?, updated_at = ? WHERE id = ?`,
			adminSlug, adminRoleID, formatTime(now), formatTime(now), id)
		got, err := s.GetUserByID(ctx, id)
		if err != nil || got == nil {
			return domain.User{}, err
		}
		return *got, nil
	}
	newID, err := businessid.New()
	if err != nil {
		return domain.User{}, err
	}
	if _, err = s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, avatar_url, email, source, external_id, role, role_id, disabled, created_at, updated_at, last_login_at)
		VALUES (?, 'admin-token', 'Admin Token', '', '', 'break_glass', 'break-glass-admin', ?, ?, 0, ?, ?, ?)`,
		newID, adminSlug, adminRoleID, formatTime(now), formatTime(now), formatTime(now)); err != nil {
		return domain.User{}, err
	}
	got, err := s.GetUserByID(ctx, newID)
	if err != nil || got == nil {
		return domain.User{}, err
	}
	return *got, nil
}

// GetUserByID fetches a user by ID, returning nil when not found.
func (s *Store) GetUserByID(ctx context.Context, id string) (*domain.User, error) {
	return getUserByIDQuery(ctx, s.db, id)
}

func getUserByIDQuery(ctx context.Context, q sqlRowQuerier, id string) (*domain.User, error) {
	var u domain.User
	var disabledInt int
	var createdAt, updatedAt, lastLoginAt string
	err := q.QueryRowContext(ctx, `
		SELECT id, username, display_name, avatar_url, email, source, external_id, role, role_id, disabled, created_at, updated_at, last_login_at
		FROM users WHERE id = ?`, id).Scan(
		&u.ID, &u.Username, &u.DisplayName, &u.AvatarURL, &u.Email, &u.Source, &u.ExternalID, &u.Role, &u.RoleID, &disabledInt, &createdAt, &updatedAt, &lastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.Disabled = disabledInt != 0
	u.CreatedAt = parseTime(createdAt)
	u.UpdatedAt = parseTime(updatedAt)
	u.LastLoginAt = parseOptionalTime(lastLoginAt)
	return &u, nil
}

// ListUsers returns all users ordered by ID.
func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, username, display_name, avatar_url, email, source, external_id, role, role_id, disabled, created_at, updated_at, last_login_at
		FROM users ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.User, 0)
	for rows.Next() {
		var u domain.User
		var disabledInt int
		var createdAt, updatedAt, lastLoginAt string
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.AvatarURL, &u.Email, &u.Source, &u.ExternalID, &u.Role, &u.RoleID, &disabledInt, &createdAt, &updatedAt, &lastLoginAt); err != nil {
			return nil, err
		}
		u.Disabled = disabledInt != 0
		u.CreatedAt = parseTime(createdAt)
		u.UpdatedAt = parseTime(updatedAt)
		u.LastLoginAt = parseOptionalTime(lastLoginAt)
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpdateUserRoleAndStatus updates a user's role and disabled state while preventing removal of the last active admin.
func (s *Store) UpdateUserRoleAndStatus(ctx context.Context, id string, role string, disabled bool) (domain.User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var curRole, curRoleID string
	var curDisabled int
	if err := tx.QueryRowContext(ctx, `SELECT role, role_id, disabled FROM users WHERE id = ?`, id).Scan(&curRole, &curRoleID, &curDisabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.User{}, domain.ErrUserNotFound
		}
		return domain.User{}, err
	}
	targetRoleID, canonicalRole, err := resolveRoleBySlug(ctx, tx, role)
	if err != nil {
		return domain.User{}, err
	}
	curIsAdmin, err := roleHasUsersManageTx(ctx, tx, curRoleID, curRole)
	if err != nil {
		return domain.User{}, err
	}
	nextIsAdmin, err := roleHasUsersManageTx(ctx, tx, targetRoleID, canonicalRole)
	if err != nil {
		return domain.User{}, err
	}
	// Prevent demoting or disabling the last active administrator.
	if curIsAdmin && curDisabled == 0 && (!nextIsAdmin || disabled) {
		otherAdmins, err := countOtherActiveAdminsTx(ctx, tx, id)
		if err != nil {
			return domain.User{}, err
		}
		if otherAdmins == 0 {
			return domain.User{}, domain.ErrLastAdmin
		}
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, role_id = ?, disabled = ?, updated_at = ? WHERE id = ?`,
		canonicalRole, targetRoleID, boolToInt(disabled), formatTime(now), id); err != nil {
		return domain.User{}, err
	}
	if disabled {
		_, _ = tx.ExecContext(ctx, `UPDATE auth_sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at = ''`, formatTime(now), id)
	}
	if err := tx.Commit(); err != nil {
		return domain.User{}, err
	}
	got, err := s.GetUserByID(ctx, id)
	if err != nil || got == nil {
		return domain.User{}, err
	}
	return *got, nil
}

// SaveUserGiteaOAuthToken stores encrypted Gitea OAuth tokens and expiration for a user.
func (s *Store) SaveUserGiteaOAuthToken(ctx context.Context, userID string, accessEnc, refreshEnc string, expiresAt *time.Time) error {
	var expStr string
	if expiresAt != nil && !expiresAt.IsZero() {
		expStr = formatTime(*expiresAt)
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET gitea_access_token_enc = ?, gitea_refresh_token_enc = ?, gitea_token_expires_at = ?, updated_at = ? WHERE id = ?`,
		accessEnc, refreshEnc, expStr, formatTime(time.Now().UTC()), userID)
	return err
}

// GetUserGiteaOAuthToken loads encrypted Gitea OAuth tokens and expiration for a user.
func (s *Store) GetUserGiteaOAuthToken(ctx context.Context, userID string) (string, string, *time.Time, error) {
	var accessEnc, refreshEnc, expStr string
	err := s.db.QueryRowContext(ctx,
		`SELECT gitea_access_token_enc, gitea_refresh_token_enc, gitea_token_expires_at FROM users WHERE id = ?`,
		userID).Scan(&accessEnc, &refreshEnc, &expStr)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil, nil
	}
	if err != nil {
		return "", "", nil, err
	}
	var expPtr *time.Time
	if t := parseOptionalTime(expStr); !t.IsZero() {
		expPtr = &t
	}
	return accessEnc, refreshEnc, expPtr, nil
}

// CreateUser creates a new pre-provisioned user account bound to an existing role.
func (s *Store) CreateUser(ctx context.Context, u domain.User) (domain.User, error) {
	username := strings.TrimSpace(u.Username)
	if username == "" {
		return domain.User{}, domain.ErrInvalidPolicy
	}
	displayName := strings.TrimSpace(u.DisplayName)
	if displayName == "" {
		displayName = username
	}
	source := strings.TrimSpace(u.Source)
	if source == "" {
		source = "manual"
	}
	roleSlug := domain.NormalizeRoleSlug(u.Role)
	if roleSlug == "" {
		roleSlug = "viewer"
	}
	newID, err := businessid.New()
	if err != nil {
		return domain.User{}, err
	}
	now := formatTime(time.Now().UTC())

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback() }()

	roleID, canonicalSlug, err := resolveRoleBySlug(ctx, tx, roleSlug)
	if err != nil {
		return domain.User{}, err
	}
	var dup int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE lower(username) = lower(?)`, username).Scan(&dup); err != nil {
		return domain.User{}, err
	}
	if dup > 0 {
		return domain.User{}, domain.ErrUserAlreadyExists
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, avatar_url, email, source, external_id, role, role_id, disabled, created_at, updated_at, last_login_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '')`,
		newID, username, displayName, strings.TrimSpace(u.AvatarURL), strings.TrimSpace(u.Email),
		source, strings.TrimSpace(u.ExternalID), canonicalSlug, roleID, boolToInt(u.Disabled), now, now); err != nil {
		return domain.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.User{}, err
	}
	got, err := s.GetUserByID(ctx, newID)
	if err != nil || got == nil {
		return domain.User{}, err
	}
	return *got, nil
}

// DeleteUser atomically deletes a user while preventing deletion of the last active administrator.
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var curRole, curRoleID string
	var curDisabled int
	err = tx.QueryRowContext(ctx, `SELECT role, role_id, disabled FROM users WHERE id = ?`, id).Scan(&curRole, &curRoleID, &curDisabled)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrUserNotFound
	}
	if err != nil {
		return err
	}
	curIsAdmin, err := roleHasUsersManageTx(ctx, tx, curRoleID, curRole)
	if err != nil {
		return err
	}
	if curIsAdmin && curDisabled == 0 {
		otherAdmins, err := countOtherActiveAdminsTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if otherAdmins == 0 {
			return domain.ErrLastAdmin
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE cli_auth_requests SET approved_user_id = NULL WHERE approved_user_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
