package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

type sqlRowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func resolveRoleBySlug(ctx context.Context, q sqlRowQuerier, slug string) (string, string, error) {
	norm := domain.NormalizeRoleSlug(slug)
	if norm == "" {
		return "", "", domain.ErrRoleNotFound
	}
	var id, canonicalSlug string
	err := q.QueryRowContext(ctx, `SELECT id, slug FROM roles WHERE lower(slug) = lower(?) LIMIT 1`, norm).Scan(&id, &canonicalSlug)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", domain.ErrRoleNotFound
	}
	if err != nil {
		return "", "", err
	}
	return id, canonicalSlug, nil
}

func resolveRoleOrFallbackViewer(ctx context.Context, q sqlRowQuerier, slug string) (string, string, error) {
	id, canonicalSlug, err := resolveRoleBySlug(ctx, q, slug)
	if err == nil {
		return id, canonicalSlug, nil
	}
	if !errors.Is(err, domain.ErrRoleNotFound) {
		return "", "", err
	}
	id, canonicalSlug, err = resolveRoleBySlug(ctx, q, "viewer")
	if err == nil {
		return id, canonicalSlug, nil
	}
	if errors.Is(err, domain.ErrRoleNotFound) {
		return domain.SystemRoleViewerID, "viewer", nil
	}
	return "", "", err
}

func roleHasUsersManageTx(ctx context.Context, tx *sql.Tx, roleID, roleSlug string) (bool, error) {
	if strings.EqualFold(strings.TrimSpace(roleSlug), "admin") {
		return true, nil
	}
	if strings.TrimSpace(roleID) == "" {
		return false, nil
	}
	var count int
	err := tx.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM role_permissions WHERE role_id = ? AND capability = 'users.manage'`,
		roleID).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func countOtherActiveAdminsTx(ctx context.Context, tx *sql.Tx, excludeUserID string) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT u.id)
		FROM users u
		LEFT JOIN role_permissions rp ON rp.role_id = u.role_id AND rp.capability = 'users.manage'
		WHERE u.disabled = 0 AND u.id != ? AND (lower(u.role) = 'admin' OR rp.capability = 'users.manage')`,
		excludeUserID).Scan(&count)
	return count, err
}

func normalizeUniqueCapabilities(perms []string) []string {
	seen := make(map[string]struct{}, len(perms))
	out := make([]string, 0, len(perms))
	for _, raw := range perms {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		if _, dup := seen[c]; dup {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

func (s *Store) loadRolePermissions(ctx context.Context, roleID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT capability FROM role_permissions WHERE role_id = ? ORDER BY capability ASC`, roleID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	perms := make([]string, 0)
	for rows.Next() {
		var capKey string
		if err := rows.Scan(&capKey); err != nil {
			return nil, err
		}
		perms = append(perms, capKey)
	}
	return perms, rows.Err()
}

// ListRoles returns all persisted RBAC roles with their permissions and assigned user counts.
func (s *Store) ListRoles(ctx context.Context) ([]domain.RoleRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.slug, r.name, r.description, r.is_system, r.rank, r.created_at, r.updated_at,
		       COALESCE(uc.cnt, 0)
		FROM roles r
		LEFT JOIN (
			SELECT role_id, COUNT(1) AS cnt FROM users GROUP BY role_id
		) uc ON uc.role_id = r.id
		ORDER BY r.rank ASC, r.slug ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]domain.RoleRecord, 0)
	indexByID := make(map[string]int)
	for rows.Next() {
		var rec domain.RoleRecord
		var isSys int
		var createdAt, updatedAt string
		if err := rows.Scan(&rec.ID, &rec.Slug, &rec.Name, &rec.Description, &isSys, &rec.Rank, &createdAt, &updatedAt, &rec.UserCount); err != nil {
			return nil, err
		}
		rec.IsSystem = isSys != 0
		rec.Permissions = make([]string, 0)
		rec.CreatedAt = parseTime(createdAt)
		rec.UpdatedAt = parseTime(updatedAt)
		indexByID[rec.ID] = len(out)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	permRows, err := s.db.QueryContext(ctx, `SELECT role_id, capability FROM role_permissions ORDER BY role_id ASC, capability ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = permRows.Close() }()
	for permRows.Next() {
		var roleID, capKey string
		if err := permRows.Scan(&roleID, &capKey); err != nil {
			return nil, err
		}
		if idx, ok := indexByID[roleID]; ok {
			out[idx].Permissions = append(out[idx].Permissions, capKey)
		}
	}
	return out, permRows.Err()
}

// GetRoleByID returns one role by UUIDv7 ID, or nil when not found.
func (s *Store) GetRoleByID(ctx context.Context, id string) (*domain.RoleRecord, error) {
	var rec domain.RoleRecord
	var isSys int
	var createdAt, updatedAt string
	err := s.db.QueryRowContext(ctx, `
		SELECT r.id, r.slug, r.name, r.description, r.is_system, r.rank, r.created_at, r.updated_at,
		       (SELECT COUNT(1) FROM users u WHERE u.role_id = r.id)
		FROM roles r
		WHERE r.id = ?`, id).Scan(
		&rec.ID, &rec.Slug, &rec.Name, &rec.Description, &isSys, &rec.Rank, &createdAt, &updatedAt, &rec.UserCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.IsSystem = isSys != 0
	rec.CreatedAt = parseTime(createdAt)
	rec.UpdatedAt = parseTime(updatedAt)
	perms, err := s.loadRolePermissions(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	rec.Permissions = perms
	return &rec, nil
}

// GetRoleBySlug returns one role by case-insensitive slug, or nil when not found.
func (s *Store) GetRoleBySlug(ctx context.Context, slug string) (*domain.RoleRecord, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM roles WHERE lower(slug) = lower(?) LIMIT 1`, domain.NormalizeRoleSlug(slug)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetRoleByID(ctx, id)
}

// CreateRole inserts a new custom role and its initial capability assignments atomically.
func (s *Store) CreateRole(ctx context.Context, role domain.RoleRecord, permissions []string) (domain.RoleRecord, error) {
	slug := domain.NormalizeRoleSlug(role.Slug)
	name := strings.TrimSpace(role.Name)
	desc := strings.TrimSpace(role.Description)
	if !domain.IsValidRoleSlug(slug) || name == "" {
		return domain.RoleRecord{}, domain.ErrInvalidPolicy
	}
	cleanPerms := normalizeUniqueCapabilities(permissions)
	newID, err := businessid.New()
	if err != nil {
		return domain.RoleRecord{}, err
	}
	now := formatTime(time.Now().UTC())

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.RoleRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM roles WHERE lower(slug) = lower(?)`, slug).Scan(&exists); err != nil {
		return domain.RoleRecord{}, err
	}
	if exists > 0 {
		return domain.RoleRecord{}, domain.ErrRoleAlreadyExists
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO roles (id, slug, name, description, is_system, rank, created_at, updated_at)
		VALUES (?, ?, ?, ?, 0, ?, ?, ?)`,
		newID, slug, name, desc, role.Rank, now, now); err != nil {
		return domain.RoleRecord{}, err
	}
	for _, capKey := range cleanPerms {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO role_permissions (role_id, capability, created_at) VALUES (?, ?, ?)`,
			newID, capKey, now); err != nil {
			return domain.RoleRecord{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.RoleRecord{}, err
	}
	got, err := s.GetRoleByID(ctx, newID)
	if err != nil || got == nil {
		return domain.RoleRecord{}, err
	}
	return *got, nil
}

func resolveUpdatedRoleSlugTx(ctx context.Context, tx *sql.Tx, roleID, curSlug, desiredSlug string, isSystem bool) (string, error) {
	candidate := domain.NormalizeRoleSlug(desiredSlug)
	if candidate == "" || candidate == strings.ToLower(curSlug) {
		return curSlug, nil
	}
	if isSystem {
		return "", domain.ErrSystemRoleProtected
	}
	if !domain.IsValidRoleSlug(candidate) {
		return "", domain.ErrInvalidPolicy
	}
	var dup int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM roles WHERE lower(slug) = lower(?) AND id != ?`, candidate, roleID).Scan(&dup); err != nil {
		return "", err
	}
	if dup > 0 {
		return "", domain.ErrRoleAlreadyExists
	}
	return candidate, nil
}

// UpdateRole updates metadata (and slug for non-system roles) on an existing role.
func (s *Store) UpdateRole(ctx context.Context, role domain.RoleRecord) (domain.RoleRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.RoleRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var curSlug, curName string
	var isSys int
	err = tx.QueryRowContext(ctx, `SELECT slug, name, is_system FROM roles WHERE id = ?`, role.ID).
		Scan(&curSlug, &curName, &isSys)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.RoleRecord{}, domain.ErrRoleNotFound
	}
	if err != nil {
		return domain.RoleRecord{}, err
	}

	nextSlug, err := resolveUpdatedRoleSlugTx(ctx, tx, role.ID, curSlug, role.Slug, isSys != 0)
	if err != nil {
		return domain.RoleRecord{}, err
	}

	nextName := strings.TrimSpace(role.Name)
	if nextName == "" {
		nextName = curName
	}
	nextDesc := strings.TrimSpace(role.Description)
	now := formatTime(time.Now().UTC())
	if _, err := tx.ExecContext(ctx,
		`UPDATE roles SET slug = ?, name = ?, description = ?, rank = ?, updated_at = ? WHERE id = ?`,
		nextSlug, nextName, nextDesc, role.Rank, now, role.ID); err != nil {
		return domain.RoleRecord{}, err
	}
	if nextSlug != curSlug {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, updated_at = ? WHERE role_id = ?`, nextSlug, now, role.ID); err != nil {
			return domain.RoleRecord{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.RoleRecord{}, err
	}
	got, err := s.GetRoleByID(ctx, role.ID)
	if err != nil || got == nil {
		return domain.RoleRecord{}, err
	}
	return *got, nil
}

// DeleteRole removes a custom role when no users are assigned to it.
func (s *Store) DeleteRole(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var slug string
	var isSys int
	err = tx.QueryRowContext(ctx, `SELECT slug, is_system FROM roles WHERE id = ?`, id).Scan(&slug, &isSys)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrRoleNotFound
	}
	if err != nil {
		return err
	}
	if isSys != 0 {
		return domain.ErrSystemRoleProtected
	}

	var assigned int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE role_id = ? OR lower(role) = lower(?)`, id, slug).Scan(&assigned); err != nil {
		return err
	}
	if assigned > 0 {
		return domain.ErrRoleInUse
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM roles WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SetRolePermissions atomically replaces all capability assignments for a role.
func (s *Store) SetRolePermissions(ctx context.Context, roleID string, permissions []string) (domain.RoleRecord, error) {
	cleanPerms := normalizeUniqueCapabilities(permissions)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.RoleRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var slug string
	var isSys int
	err = tx.QueryRowContext(ctx, `SELECT slug, is_system FROM roles WHERE id = ?`, roleID).Scan(&slug, &isSys)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.RoleRecord{}, domain.ErrRoleNotFound
	}
	if err != nil {
		return domain.RoleRecord{}, err
	}
	if isSys != 0 && strings.EqualFold(slug, "admin") {
		hasUsersManage := false
		for _, p := range cleanPerms {
			if p == "users.manage" {
				hasUsersManage = true
				break
			}
		}
		if !hasUsersManage {
			return domain.RoleRecord{}, domain.ErrAdminLockout
		}
	}

	now := formatTime(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, `DELETE FROM role_permissions WHERE role_id = ?`, roleID); err != nil {
		return domain.RoleRecord{}, err
	}
	for _, capKey := range cleanPerms {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO role_permissions (role_id, capability, created_at) VALUES (?, ?, ?)`,
			roleID, capKey, now); err != nil {
			return domain.RoleRecord{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE roles SET updated_at = ? WHERE id = ?`, now, roleID); err != nil {
		return domain.RoleRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.RoleRecord{}, err
	}
	got, err := s.GetRoleByID(ctx, roleID)
	if err != nil || got == nil {
		return domain.RoleRecord{}, err
	}
	return *got, nil
}

// GetRolePermissionsBySlug returns the capability list assigned to slug.
func (s *Store) GetRolePermissionsBySlug(ctx context.Context, slug string) ([]string, error) {
	roleID, _, err := resolveRoleBySlug(ctx, s.db, slug)
	if err != nil {
		return nil, err
	}
	return s.loadRolePermissions(ctx, roleID)
}
