package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

// --- Auth Sessions (Refresh Token Rotation + Family Reuse Detection) ---

func marshalStringSlice(list []string) string {
	if len(list) == 0 {
		return "[]"
	}
	b, err := json.Marshal(list)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func unmarshalStringSlice(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func normalizeSessionKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "cli":
		return "cli"
	case "mcp":
		return "mcp"
	default:
		return "web"
	}
}

// CreateAuthSession persists a new refresh-token auth session.
func (s *Store) CreateAuthSession(ctx context.Context, sess domain.AuthSession) (domain.AuthSession, error) {
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = time.Now().UTC()
	}
	if strings.TrimSpace(sess.ID) == "" {
		newID, err := businessid.New()
		if err != nil {
			return domain.AuthSession{}, err
		}
		sess.ID = newID
	}
	sess.SessionKind = normalizeSessionKind(sess.SessionKind)
	scopesJSON := marshalStringSlice(sess.Scopes)
	allowedReposJSON := marshalStringSlice(sess.AllowedRepos)
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO auth_sessions (
			id, family_id, user_id, token_hash, rotated_from_id, consumed_at, revoked_at,
			expires_at, user_agent, ip, created_at,
			session_kind, client_name, role_cap, scopes_json, allowed_repos_json
		)
		VALUES (?, ?, ?, ?, ?, '', '', ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.FamilyID, sess.UserID, sess.TokenHash, nullIfEmpty(sess.RotatedFromID),
		formatTime(sess.ExpiresAt), sess.UserAgent, sess.IP, formatTime(sess.CreatedAt),
		sess.SessionKind, sess.ClientName, sess.RoleCap, scopesJSON, allowedReposJSON); err != nil {
		return domain.AuthSession{}, err
	}
	if sess.AllowedRepos == nil {
		sess.AllowedRepos = []string{}
	}
	return sess, nil
}

// FindAuthSessionByTokenHash fetches an auth session matching the hashed refresh token.
func (s *Store) FindAuthSessionByTokenHash(ctx context.Context, tokenHash string) (*domain.AuthSession, error) {
	var cur domain.AuthSession
	var rotatedFrom sql.NullString
	var consumedAt, revokedAt, expiresAt, createdAt, scopesRaw, allowedReposRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, family_id, user_id, token_hash, rotated_from_id, consumed_at, revoked_at,
		       expires_at, user_agent, ip, created_at, session_kind, client_name, role_cap, scopes_json, allowed_repos_json
		FROM auth_sessions WHERE token_hash = ? LIMIT 1`, tokenHash).Scan(
		&cur.ID, &cur.FamilyID, &cur.UserID, &cur.TokenHash, &rotatedFrom,
		&consumedAt, &revokedAt, &expiresAt, &cur.UserAgent, &cur.IP, &createdAt,
		&cur.SessionKind, &cur.ClientName, &cur.RoleCap, &scopesRaw, &allowedReposRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cur.RotatedFromID = rotatedFrom.String
	cur.SessionKind = normalizeSessionKind(cur.SessionKind)
	cur.ConsumedAt = parseOptionalTime(consumedAt)
	cur.RevokedAt = parseOptionalTime(revokedAt)
	cur.ExpiresAt = parseTime(expiresAt)
	cur.CreatedAt = parseTime(createdAt)
	cur.Scopes = unmarshalStringSlice(scopesRaw)
	cur.AllowedRepos = unmarshalStringSlice(allowedReposRaw)
	return &cur, nil
}

// GetAuthSessionFamilyStatus returns whether a session family currently has an active unrevoked token.
func (s *Store) GetAuthSessionFamilyStatus(ctx context.Context, familyID string) (*domain.AuthSessionFamilyStatus, error) {
	familyID = strings.TrimSpace(familyID)
	if familyID == "" {
		return &domain.AuthSessionFamilyStatus{Active: false}, nil
	}
	nowStr := formatTime(time.Now().UTC())
	var st domain.AuthSessionFamilyStatus
	var scopesRaw, allowedReposRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT family_id, user_id, session_kind, client_name, role_cap, scopes_json, allowed_repos_json
		FROM auth_sessions
		WHERE family_id = ? AND consumed_at = '' AND revoked_at = '' AND expires_at > ?
		ORDER BY id DESC
		LIMIT 1`, familyID, nowStr).Scan(
		&st.FamilyID, &st.UserID, &st.SessionKind, &st.ClientName, &st.RoleCap, &scopesRaw, &allowedReposRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return &domain.AuthSessionFamilyStatus{FamilyID: familyID, Active: false}, nil
	}
	if err != nil {
		return nil, err
	}
	st.Active = true
	st.SessionKind = normalizeSessionKind(st.SessionKind)
	st.Scopes = unmarshalStringSlice(scopesRaw)
	st.AllowedRepos = unmarshalStringSlice(allowedReposRaw)
	return &st, nil
}

// RotateAuthSession atomically consumes oldTokenHash and issues a successor session, revoking the family on replay.
func (s *Store) RotateAuthSession(
	ctx context.Context,
	oldTokenHash, newTokenHash string,
	newExpiresAt time.Time,
	userAgent, ip string,
) (domain.AuthSession, string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.AuthSession{}, "", err
	}
	defer func() { _ = tx.Rollback() }()

	cur, consumedAt, revokedAt, err := loadAuthSessionByTokenHashTx(ctx, tx, oldTokenHash)
	if err != nil {
		return domain.AuthSession{}, "", err
	}
	now := time.Now().UTC()

	// Reuse detection: an already-consumed or revoked token was replayed -> revoke entire family!
	if consumedAt != "" || revokedAt != "" {
		return domain.AuthSession{}, cur.FamilyID, revokeSessionFamilyTx(ctx, tx, cur.FamilyID, now)
	}
	if now.After(cur.ExpiresAt) {
		_, _ = tx.ExecContext(ctx, `UPDATE auth_sessions SET revoked_at = ? WHERE id = ?`, formatTime(now), cur.ID)
		_ = tx.Commit()
		return domain.AuthSession{}, "", domain.ErrUnauthorized
	}

	// Atomically consume old token and issue successor in the same family,
	// preserving session_kind, client_name, role_cap, and scopes_json!
	res, err := tx.ExecContext(ctx,
		`UPDATE auth_sessions SET consumed_at = ? WHERE id = ? AND consumed_at = '' AND revoked_at = ''`,
		formatTime(now), cur.ID)
	if err != nil {
		return domain.AuthSession{}, "", err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return domain.AuthSession{}, cur.FamilyID, revokeSessionFamilyTx(ctx, tx, cur.FamilyID, now)
	}

	if userAgent == "" {
		userAgent = cur.UserAgent
	}
	if ip == "" {
		ip = cur.IP
	}
	newID, err := businessid.New()
	if err != nil {
		return domain.AuthSession{}, "", err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO auth_sessions (
			id, family_id, user_id, token_hash, rotated_from_id, consumed_at, revoked_at,
			expires_at, user_agent, ip, created_at,
			session_kind, client_name, role_cap, scopes_json, allowed_repos_json
		)
		VALUES (?, ?, ?, ?, ?, '', '', ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		newID, cur.FamilyID, cur.UserID, newTokenHash, cur.ID, formatTime(newExpiresAt), userAgent, ip, formatTime(now),
		cur.SessionKind, cur.ClientName, cur.RoleCap, marshalStringSlice(cur.Scopes), marshalStringSlice(cur.AllowedRepos)); err != nil {
		return domain.AuthSession{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return domain.AuthSession{}, "", err
	}
	return domain.AuthSession{
		ID:            newID,
		FamilyID:      cur.FamilyID,
		UserID:        cur.UserID,
		TokenHash:     newTokenHash,
		RotatedFromID: cur.ID,
		ExpiresAt:     newExpiresAt,
		UserAgent:     userAgent,
		IP:            ip,
		CreatedAt:     now,
		SessionKind:   cur.SessionKind,
		ClientName:    cur.ClientName,
		RoleCap:       cur.RoleCap,
		Scopes:        cur.Scopes,
		AllowedRepos:  cur.AllowedRepos,
	}, "", nil
}

func loadAuthSessionByTokenHashTx(ctx context.Context, tx *sql.Tx, tokenHash string) (domain.AuthSession, string, string, error) {
	var cur domain.AuthSession
	var rotatedFrom sql.NullString
	var consumedAt, revokedAt, expiresAt, createdAt, scopesRaw, allowedReposRaw string
	err := tx.QueryRowContext(ctx, `
		SELECT id, family_id, user_id, token_hash, rotated_from_id, consumed_at, revoked_at,
		       expires_at, user_agent, ip, created_at, session_kind, client_name, role_cap, scopes_json, allowed_repos_json
		FROM auth_sessions WHERE token_hash = ? LIMIT 1`, tokenHash).Scan(
		&cur.ID, &cur.FamilyID, &cur.UserID, &cur.TokenHash, &rotatedFrom,
		&consumedAt, &revokedAt, &expiresAt, &cur.UserAgent, &cur.IP, &createdAt,
		&cur.SessionKind, &cur.ClientName, &cur.RoleCap, &scopesRaw, &allowedReposRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AuthSession{}, "", "", domain.ErrUnauthorized
	}
	if err != nil {
		return domain.AuthSession{}, "", "", err
	}
	cur.RotatedFromID = rotatedFrom.String
	cur.ExpiresAt = parseTime(expiresAt)
	cur.SessionKind = normalizeSessionKind(cur.SessionKind)
	cur.Scopes = unmarshalStringSlice(scopesRaw)
	cur.AllowedRepos = unmarshalStringSlice(allowedReposRaw)
	return cur, consumedAt, revokedAt, nil
}

func revokeSessionFamilyTx(ctx context.Context, tx *sql.Tx, familyID string, now time.Time) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE auth_sessions SET revoked_at = ? WHERE family_id = ? AND revoked_at = ''`,
		formatTime(now), familyID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return domain.ErrTokenReused
}

// RevokeAuthSessionFamily revokes all unrevoked sessions belonging to familyID.
func (s *Store) RevokeAuthSessionFamily(ctx context.Context, familyID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE auth_sessions SET revoked_at = ? WHERE family_id = ? AND revoked_at = ''`,
		formatTime(time.Now().UTC()), familyID)
	return err
}

// ListActiveAuthSessions returns all non-consumed, non-revoked, unexpired auth sessions, optionally filtered by userID.
func (s *Store) ListActiveAuthSessions(ctx context.Context, userID string) ([]domain.AuthSession, error) {
	nowStr := formatTime(time.Now().UTC())
	query := `
		SELECT s.id, s.family_id, s.user_id, u.username, s.rotated_from_id, s.expires_at, s.user_agent, s.ip, s.created_at,
		       s.session_kind, s.client_name, s.role_cap, s.scopes_json, s.allowed_repos_json
		FROM auth_sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.consumed_at = '' AND s.revoked_at = '' AND s.expires_at > ?`
	var args []any
	args = append(args, nowStr)
	if strings.TrimSpace(userID) != "" {
		query += ` AND s.user_id = ?`
		args = append(args, userID)
	}
	query += ` ORDER BY s.created_at DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.AuthSession, 0)
	for rows.Next() {
		var sess domain.AuthSession
		var rotatedFrom sql.NullString
		var expStr, crtStr, scopesRaw, allowedReposRaw string
		if err := rows.Scan(
			&sess.ID, &sess.FamilyID, &sess.UserID, &sess.Username, &rotatedFrom,
			&expStr, &sess.UserAgent, &sess.IP, &crtStr,
			&sess.SessionKind, &sess.ClientName, &sess.RoleCap, &scopesRaw, &allowedReposRaw,
		); err != nil {
			return nil, err
		}
		sess.RotatedFromID = rotatedFrom.String
		sess.ExpiresAt = parseTime(expStr)
		sess.CreatedAt = parseTime(crtStr)
		sess.SessionKind = normalizeSessionKind(sess.SessionKind)
		sess.Scopes = unmarshalStringSlice(scopesRaw)
		sess.AllowedRepos = unmarshalStringSlice(allowedReposRaw)
		out = append(out, sess)
	}
	return out, rows.Err()
}

// DeleteExpiredAuthSessions removes auth sessions expired, revoked, or consumed before the cutoff time.
func (s *Store) DeleteExpiredAuthSessions(ctx context.Context, before time.Time) error {
	cutoff := formatTime(before.UTC())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE auth_sessions
		SET rotated_from_id = NULL
		WHERE rotated_from_id IN (
			SELECT id FROM auth_sessions
			WHERE expires_at < ?
			   OR (revoked_at != '' AND revoked_at < ?)
			   OR (consumed_at != '' AND consumed_at < ?)
		)`, cutoff, cutoff, cutoff); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM auth_sessions
		WHERE expires_at < ?
		   OR (revoked_at != '' AND revoked_at < ?)
		   OR (consumed_at != '' AND consumed_at < ?)`, cutoff, cutoff, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}
