package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

const activeBatchStatesSQL = `('BUILDING', 'WAITING_CI', 'MERGING')`
const batchSelectCols = `id, repo_full_name, base_branch, base_sha, batch_branch, batch_pr_number, batch_pr_url,
       batch_head_sha, state, member_prs_json, member_commits_json,
       last_error, last_ci_summary, last_ci_url,
       created_at, state_entered_at, updated_at, completed_at, ci_observation_json`

func (s *Store) CreateBatch(ctx context.Context, batch domain.QueueBatch) (domain.QueueBatch, error) {
	now := time.Now().UTC()
	if batch.CreatedAt.IsZero() {
		batch.CreatedAt = now
	}
	if batch.StateEnteredAt.IsZero() {
		batch.StateEnteredAt = now
	}
	batch.UpdatedAt = now
	membersJSON := marshalInts(batch.MemberPRs)
	commitsJSON := marshalIntStringMap(batch.MemberCommits)

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO queue_batches (
			repo_full_name, base_branch, base_sha, batch_branch, batch_pr_number, batch_pr_url,
			batch_head_sha, state, member_prs_json, member_commits_json,
			last_error, last_ci_summary, last_ci_url,
			created_at, state_entered_at, updated_at, completed_at, ci_observation_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		batch.RepoFullName, batch.BaseBranch, batch.BaseSHA, batch.BatchBranch, batch.BatchPRNumber, batch.BatchPRURL,
		batch.BatchHeadSHA, string(batch.State), membersJSON, commitsJSON,
		batch.LastError, batch.LastCISummary, batch.LastCIURL,
		formatTime(batch.CreatedAt), formatTime(batch.StateEnteredAt), formatTime(batch.UpdatedAt), formatOptionalTime(batch.CompletedAt), marshalCIObservation(batch.CIObservation))
	if err != nil {
		if strings.Contains(err.Error(), "idx_queue_batches_single_active") {
			return domain.QueueBatch{}, domain.ErrActiveHeadExists
		}
		return domain.QueueBatch{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.QueueBatch{}, err
	}
	batch.ID = id
	return batch, nil
}

func (s *Store) UpdateBatch(ctx context.Context, batch domain.QueueBatch) error {
	if batch.UpdatedAt.IsZero() {
		batch.UpdatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE queue_batches SET
			base_sha = ?, batch_branch = ?, batch_pr_number = ?, batch_pr_url = ?,
			batch_head_sha = ?, state = ?, member_prs_json = ?, member_commits_json = ?,
			last_error = ?, last_ci_summary = ?, last_ci_url = ?,
			state_entered_at = ?, updated_at = ?, completed_at = ?, ci_observation_json = ?
		WHERE id = ?`,
		batch.BaseSHA, batch.BatchBranch, batch.BatchPRNumber, batch.BatchPRURL,
		batch.BatchHeadSHA, string(batch.State), marshalInts(batch.MemberPRs), marshalIntStringMap(batch.MemberCommits),
		batch.LastError, batch.LastCISummary, batch.LastCIURL,
		formatTime(batch.StateEnteredAt), formatTime(batch.UpdatedAt), formatOptionalTime(batch.CompletedAt), marshalCIObservation(batch.CIObservation), batch.ID)
	return err
}

func (s *Store) GetActiveBatch(ctx context.Context, repoFullName, baseBranch string) (*domain.QueueBatch, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+batchSelectCols+`
		FROM queue_batches
		WHERE lower(repo_full_name) = lower(?) AND base_branch = ? AND state IN `+activeBatchStatesSQL+`
		LIMIT 1`, repoFullName, baseBranch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	list, err := scanBatches(rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

func (s *Store) ListActiveBatches(ctx context.Context) ([]domain.QueueBatch, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+batchSelectCols+`
		FROM queue_batches
		WHERE state IN `+activeBatchStatesSQL+`
		ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanBatches(rows)
}

func (s *Store) ListActiveBatchesByRepo(ctx context.Context, repoFullName string) ([]domain.QueueBatch, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+batchSelectCols+`
		FROM queue_batches
		WHERE lower(repo_full_name) = lower(?) AND state IN `+activeBatchStatesSQL+`
		ORDER BY id ASC`, repoFullName)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanBatches(rows)
}

func scanBatches(rows *sql.Rows) ([]domain.QueueBatch, error) {
	out := make([]domain.QueueBatch, 0)
	for rows.Next() {
		var b domain.QueueBatch
		var stateStr, membersRaw, commitsRaw, createdAt, enteredAt, updatedAt, completedAt, ciRaw string
		if err := rows.Scan(
			&b.ID, &b.RepoFullName, &b.BaseBranch, &b.BaseSHA, &b.BatchBranch, &b.BatchPRNumber, &b.BatchPRURL,
			&b.BatchHeadSHA, &stateStr, &membersRaw, &commitsRaw,
			&b.LastError, &b.LastCISummary, &b.LastCIURL,
			&createdAt, &enteredAt, &updatedAt, &completedAt, &ciRaw,
		); err != nil {
			return nil, err
		}
		b.State = domain.BatchState(stateStr)
		_ = json.Unmarshal([]byte(membersRaw), &b.MemberPRs)
		if b.MemberPRs == nil {
			b.MemberPRs = []int{}
		}
		b.MemberCommits = unmarshalIntStringMap(commitsRaw)
		b.CreatedAt = parseTime(createdAt)
		b.StateEnteredAt = parseTime(enteredAt)
		b.UpdatedAt = parseTime(updatedAt)
		b.CompletedAt = parseOptionalTime(completedAt)
		_ = json.Unmarshal([]byte(ciRaw), &b.CIObservation)
		out = append(out, b)
	}
	return out, rows.Err()
}

func marshalIntStringMap(m map[int]string) string {
	if len(m) == 0 {
		return "{}"
	}
	strMap := make(map[string]string, len(m))
	for k, v := range m {
		strMap[strconv.Itoa(k)] = v
	}
	b, _ := json.Marshal(strMap)
	return string(b)
}

func unmarshalIntStringMap(raw string) map[int]string {
	if strings.TrimSpace(raw) == "" {
		return map[int]string{}
	}
	var strMap map[string]string
	if err := json.Unmarshal([]byte(raw), &strMap); err != nil {
		return map[int]string{}
	}
	out := make(map[int]string, len(strMap))
	for k, v := range strMap {
		if n, err := strconv.Atoi(k); err == nil {
			out[n] = v
		}
	}
	return out
}

// --- System Secrets ---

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

func (s *Store) UpsertUserByExternal(ctx context.Context, u domain.User, defaultRole string) (domain.User, error) {
	now := time.Now().UTC()
	if defaultRole == "" {
		defaultRole = "viewer"
	}
	var existingID int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM users WHERE (source = ? AND external_id != '' AND external_id = ?) OR (source = ? AND lower(username) = lower(?)) LIMIT 1`,
		u.Source, u.ExternalID, u.Source, u.Username).Scan(&existingID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return domain.User{}, err
	}
	if existingID > 0 {
		_, err = s.db.ExecContext(ctx, `
			UPDATE users SET
				username = ?, display_name = ?, avatar_url = ?, email = ?,
				external_id = CASE WHEN ? != '' THEN ? ELSE external_id END,
				updated_at = ?, last_login_at = ?
			WHERE id = ?`,
			u.Username, u.DisplayName, u.AvatarURL, u.Email,
			u.ExternalID, u.ExternalID,
			formatTime(now), formatTime(now), existingID)
		if err != nil {
			return domain.User{}, err
		}
		got, err := s.GetUserByID(ctx, existingID)
		if err != nil || got == nil {
			return domain.User{}, err
		}
		return *got, nil
	}

	role := u.Role
	if role == "" {
		role = defaultRole
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO users (username, display_name, avatar_url, email, source, external_id, role, disabled, created_at, updated_at, last_login_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
		u.Username, u.DisplayName, u.AvatarURL, u.Email, u.Source, u.ExternalID, role,
		formatTime(now), formatTime(now), formatTime(now))
	if err != nil {
		return domain.User{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.User{}, err
	}
	got, err := s.GetUserByID(ctx, id)
	if err != nil || got == nil {
		return domain.User{}, err
	}
	return *got, nil
}

func (s *Store) EnsureBreakGlassUser(ctx context.Context) (domain.User, error) {
	now := time.Now().UTC()
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE source = 'break_glass' AND lower(username) = 'admin-token' LIMIT 1`).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return domain.User{}, err
	}
	if id > 0 {
		_, _ = s.db.ExecContext(ctx, `UPDATE users SET role = 'admin', disabled = 0, last_login_at = ?, updated_at = ? WHERE id = ?`,
			formatTime(now), formatTime(now), id)
		got, err := s.GetUserByID(ctx, id)
		if err != nil || got == nil {
			return domain.User{}, err
		}
		return *got, nil
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO users (username, display_name, avatar_url, email, source, external_id, role, disabled, created_at, updated_at, last_login_at)
		VALUES ('admin-token', 'Admin Token', '', '', 'break_glass', 'break-glass-admin', 'admin', 0, ?, ?, ?)`,
		formatTime(now), formatTime(now), formatTime(now))
	if err != nil {
		return domain.User{}, err
	}
	newID, err := res.LastInsertId()
	if err != nil {
		return domain.User{}, err
	}
	got, err := s.GetUserByID(ctx, newID)
	if err != nil || got == nil {
		return domain.User{}, err
	}
	return *got, nil
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*domain.User, error) {
	var u domain.User
	var disabledInt int
	var createdAt, updatedAt, lastLoginAt string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, avatar_url, email, source, external_id, role, disabled, created_at, updated_at, last_login_at
		FROM users WHERE id = ?`, id).Scan(
		&u.ID, &u.Username, &u.DisplayName, &u.AvatarURL, &u.Email, &u.Source, &u.ExternalID, &u.Role, &disabledInt, &createdAt, &updatedAt, &lastLoginAt)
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

func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, username, display_name, avatar_url, email, source, external_id, role, disabled, created_at, updated_at, last_login_at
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
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.AvatarURL, &u.Email, &u.Source, &u.ExternalID, &u.Role, &disabledInt, &createdAt, &updatedAt, &lastLoginAt); err != nil {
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

func (s *Store) UpdateUserRoleAndStatus(ctx context.Context, id int64, role string, disabled bool) (domain.User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var curRole string
	var curDisabled int
	if err := tx.QueryRowContext(ctx, `SELECT role, disabled FROM users WHERE id = ?`, id).Scan(&curRole, &curDisabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.User{}, domain.ErrNotFound
		}
		return domain.User{}, err
	}
	// Prevent demoting or disabling the last active admin.
	if curRole == "admin" && curDisabled == 0 && (role != "admin" || disabled) {
		var otherAdmins int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE role = 'admin' AND disabled = 0 AND id != ?`, id).Scan(&otherAdmins); err != nil {
			return domain.User{}, err
		}
		if otherAdmins == 0 {
			return domain.User{}, domain.ErrLastAdmin
		}
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, disabled = ?, updated_at = ? WHERE id = ?`,
		role, boolToInt(disabled), formatTime(now), id); err != nil {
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

func (s *Store) SaveUserGiteaOAuthToken(ctx context.Context, userID int64, accessEnc, refreshEnc string, expiresAt *time.Time) error {
	var expStr string
	if expiresAt != nil && !expiresAt.IsZero() {
		expStr = formatTime(*expiresAt)
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET gitea_access_token_enc = ?, gitea_refresh_token_enc = ?, gitea_token_expires_at = ?, updated_at = ? WHERE id = ?`,
		accessEnc, refreshEnc, expStr, formatTime(time.Now().UTC()), userID)
	return err
}

func (s *Store) GetUserGiteaOAuthToken(ctx context.Context, userID int64) (string, string, *time.Time, error) {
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

func (s *Store) CreateAuthSession(ctx context.Context, sess domain.AuthSession) (domain.AuthSession, error) {
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = time.Now().UTC()
	}
	sess.SessionKind = normalizeSessionKind(sess.SessionKind)
	scopesJSON := marshalStringSlice(sess.Scopes)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO auth_sessions (
			family_id, user_id, token_hash, rotated_from_id, consumed_at, revoked_at,
			expires_at, user_agent, ip, created_at,
			session_kind, client_name, role_cap, scopes_json
		)
		VALUES (?, ?, ?, ?, '', '', ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.FamilyID, sess.UserID, sess.TokenHash, sess.RotatedFromID,
		formatTime(sess.ExpiresAt), sess.UserAgent, sess.IP, formatTime(sess.CreatedAt),
		sess.SessionKind, sess.ClientName, sess.RoleCap, scopesJSON)
	if err != nil {
		return domain.AuthSession{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.AuthSession{}, err
	}
	sess.ID = id
	return sess, nil
}

func (s *Store) FindAuthSessionByTokenHash(ctx context.Context, tokenHash string) (*domain.AuthSession, error) {
	var cur domain.AuthSession
	var consumedAt, revokedAt, expiresAt, createdAt, scopesRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, family_id, user_id, token_hash, rotated_from_id, consumed_at, revoked_at,
		       expires_at, user_agent, ip, created_at, session_kind, client_name, role_cap, scopes_json
		FROM auth_sessions WHERE token_hash = ? LIMIT 1`, tokenHash).Scan(
		&cur.ID, &cur.FamilyID, &cur.UserID, &cur.TokenHash, &cur.RotatedFromID,
		&consumedAt, &revokedAt, &expiresAt, &cur.UserAgent, &cur.IP, &createdAt,
		&cur.SessionKind, &cur.ClientName, &cur.RoleCap, &scopesRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cur.SessionKind = normalizeSessionKind(cur.SessionKind)
	cur.ConsumedAt = parseOptionalTime(consumedAt)
	cur.RevokedAt = parseOptionalTime(revokedAt)
	cur.ExpiresAt = parseTime(expiresAt)
	cur.CreatedAt = parseTime(createdAt)
	cur.Scopes = unmarshalStringSlice(scopesRaw)
	return &cur, nil
}

func (s *Store) GetAuthSessionFamilyStatus(ctx context.Context, familyID string) (*domain.AuthSessionFamilyStatus, error) {
	familyID = strings.TrimSpace(familyID)
	if familyID == "" {
		return &domain.AuthSessionFamilyStatus{Active: false}, nil
	}
	nowStr := formatTime(time.Now().UTC())
	var st domain.AuthSessionFamilyStatus
	var scopesRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT family_id, user_id, session_kind, client_name, role_cap, scopes_json
		FROM auth_sessions
		WHERE family_id = ? AND consumed_at = '' AND revoked_at = '' AND expires_at > ?
		ORDER BY id DESC
		LIMIT 1`, familyID, nowStr).Scan(
		&st.FamilyID, &st.UserID, &st.SessionKind, &st.ClientName, &st.RoleCap, &scopesRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return &domain.AuthSessionFamilyStatus{FamilyID: familyID, Active: false}, nil
	}
	if err != nil {
		return nil, err
	}
	st.Active = true
	st.SessionKind = normalizeSessionKind(st.SessionKind)
	st.Scopes = unmarshalStringSlice(scopesRaw)
	return &st, nil
}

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

	var cur domain.AuthSession
	var consumedAt, revokedAt, expiresAt, createdAt, scopesRaw string
	err = tx.QueryRowContext(ctx, `
		SELECT id, family_id, user_id, token_hash, rotated_from_id, consumed_at, revoked_at,
		       expires_at, user_agent, ip, created_at, session_kind, client_name, role_cap, scopes_json
		FROM auth_sessions WHERE token_hash = ? LIMIT 1`, oldTokenHash).Scan(
		&cur.ID, &cur.FamilyID, &cur.UserID, &cur.TokenHash, &cur.RotatedFromID,
		&consumedAt, &revokedAt, &expiresAt, &cur.UserAgent, &cur.IP, &createdAt,
		&cur.SessionKind, &cur.ClientName, &cur.RoleCap, &scopesRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AuthSession{}, "", domain.ErrUnauthorized
	}
	if err != nil {
		return domain.AuthSession{}, "", err
	}
	now := time.Now().UTC()
	cur.ExpiresAt = parseTime(expiresAt)
	cur.SessionKind = normalizeSessionKind(cur.SessionKind)
	cur.Scopes = unmarshalStringSlice(scopesRaw)

	// Reuse detection: an already-consumed or revoked token was replayed -> revoke entire family!
	if consumedAt != "" || revokedAt != "" {
		if _, rErr := tx.ExecContext(ctx,
			`UPDATE auth_sessions SET revoked_at = ? WHERE family_id = ? AND revoked_at = ''`,
			formatTime(now), cur.FamilyID); rErr != nil {
			return domain.AuthSession{}, "", rErr
		}
		if cErr := tx.Commit(); cErr != nil {
			return domain.AuthSession{}, "", cErr
		}
		return domain.AuthSession{}, cur.FamilyID, domain.ErrTokenReused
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
	affected, _ := res.RowsAffected()
	if affected == 0 {
		// Concurrent rotation race: treat as reuse and revoke family.
		_, _ = tx.ExecContext(ctx, `UPDATE auth_sessions SET revoked_at = ? WHERE family_id = ? AND revoked_at = ''`, formatTime(now), cur.FamilyID)
		_ = tx.Commit()
		return domain.AuthSession{}, cur.FamilyID, domain.ErrTokenReused
	}

	if userAgent == "" {
		userAgent = cur.UserAgent
	}
	if ip == "" {
		ip = cur.IP
	}
	ins, err := tx.ExecContext(ctx, `
		INSERT INTO auth_sessions (
			family_id, user_id, token_hash, rotated_from_id, consumed_at, revoked_at,
			expires_at, user_agent, ip, created_at,
			session_kind, client_name, role_cap, scopes_json
		)
		VALUES (?, ?, ?, ?, '', '', ?, ?, ?, ?, ?, ?, ?, ?)`,
		cur.FamilyID, cur.UserID, newTokenHash, cur.ID, formatTime(newExpiresAt), userAgent, ip, formatTime(now),
		cur.SessionKind, cur.ClientName, cur.RoleCap, marshalStringSlice(cur.Scopes))
	if err != nil {
		return domain.AuthSession{}, "", err
	}
	newID, err := ins.LastInsertId()
	if err != nil {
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
	}, "", nil
}

func (s *Store) RevokeAuthSessionFamily(ctx context.Context, familyID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE auth_sessions SET revoked_at = ? WHERE family_id = ? AND revoked_at = ''`,
		formatTime(time.Now().UTC()), familyID)
	return err
}

func (s *Store) ListActiveAuthSessions(ctx context.Context, userID int64) ([]domain.AuthSession, error) {
	nowStr := formatTime(time.Now().UTC())
	query := `
		SELECT s.id, s.family_id, s.user_id, u.username, s.rotated_from_id, s.expires_at, s.user_agent, s.ip, s.created_at,
		       s.session_kind, s.client_name, s.role_cap, s.scopes_json
		FROM auth_sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.consumed_at = '' AND s.revoked_at = '' AND s.expires_at > ?`
	var args []any
	args = append(args, nowStr)
	if userID > 0 {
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
		var expStr, crtStr, scopesRaw string
		if err := rows.Scan(
			&sess.ID, &sess.FamilyID, &sess.UserID, &sess.Username, &sess.RotatedFromID,
			&expStr, &sess.UserAgent, &sess.IP, &crtStr,
			&sess.SessionKind, &sess.ClientName, &sess.RoleCap, &scopesRaw,
		); err != nil {
			return nil, err
		}
		sess.ExpiresAt = parseTime(expStr)
		sess.CreatedAt = parseTime(crtStr)
		sess.SessionKind = normalizeSessionKind(sess.SessionKind)
		sess.Scopes = unmarshalStringSlice(scopesRaw)
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *Store) DeleteExpiredAuthSessions(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM auth_sessions WHERE expires_at < ? OR (revoked_at != '' AND revoked_at < ?)`,
		formatTime(before.UTC()), formatTime(before.UTC()))
	return err
}

// --- Service API Tokens ---

func (s *Store) CreateAPIToken(ctx context.Context, tok domain.APIToken) (domain.APIToken, error) {
	if tok.CreatedAt.IsZero() {
		tok.CreatedAt = time.Now().UTC()
	}
	scopesJSON, _ := json.Marshal(tok.Scopes)
	if len(tok.Scopes) == 0 {
		scopesJSON = []byte("[]")
	}
	var expStr string
	if tok.ExpiresAt != nil && !tok.ExpiresAt.IsZero() {
		expStr = formatTime(*tok.ExpiresAt)
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO api_tokens (name, user_id, role, scopes_json, token_prefix, token_hash, last_used_at, expires_at, revoked_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, '', ?, '', ?)`,
		tok.Name, tok.UserID, tok.Role, string(scopesJSON), tok.TokenPrefix, tok.TokenHash, expStr, formatTime(tok.CreatedAt))
	if err != nil {
		return domain.APIToken{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.APIToken{}, err
	}
	tok.ID = id
	return tok, nil
}

func (s *Store) FindAPITokenByHash(ctx context.Context, tokenHash string) (*domain.APIToken, error) {
	var tok domain.APIToken
	var scopesRaw, lastUsed, expiresAt, revokedAt, createdAt string
	err := s.db.QueryRowContext(ctx, `
		SELECT t.id, t.name, t.user_id, u.username, t.role, t.scopes_json, t.token_prefix, t.token_hash, t.last_used_at, t.expires_at, t.revoked_at, t.created_at
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = ? LIMIT 1`, tokenHash).Scan(
		&tok.ID, &tok.Name, &tok.UserID, &tok.Username, &tok.Role, &scopesRaw, &tok.TokenPrefix, &tok.TokenHash, &lastUsed, &expiresAt, &revokedAt, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(scopesRaw), &tok.Scopes)
	if tok.Scopes == nil {
		tok.Scopes = []string{}
	}
	tok.CreatedAt = parseTime(createdAt)
	if t := parseOptionalTime(lastUsed); !t.IsZero() {
		tok.LastUsedAt = &t
	}
	if t := parseOptionalTime(expiresAt); !t.IsZero() {
		tok.ExpiresAt = &t
	}
	if t := parseOptionalTime(revokedAt); !t.IsZero() {
		tok.RevokedAt = &t
	}
	return &tok, nil
}

func (s *Store) TouchAPIToken(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, formatTime(at.UTC()), id)
	return err
}

func (s *Store) ListAPITokens(ctx context.Context, userID int64) ([]domain.APIToken, error) {
	query := `
		SELECT t.id, t.name, t.user_id, u.username, t.role, t.scopes_json, t.token_prefix, t.last_used_at, t.expires_at, t.revoked_at, t.created_at
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id`
	var args []any
	if userID > 0 {
		query += ` WHERE t.user_id = ?`
		args = append(args, userID)
	}
	query += ` ORDER BY t.id DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.APIToken, 0)
	for rows.Next() {
		var tok domain.APIToken
		var scopesRaw, lastUsed, expiresAt, revokedAt, createdAt string
		if err := rows.Scan(&tok.ID, &tok.Name, &tok.UserID, &tok.Username, &tok.Role, &scopesRaw, &tok.TokenPrefix, &lastUsed, &expiresAt, &revokedAt, &createdAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(scopesRaw), &tok.Scopes)
		if tok.Scopes == nil {
			tok.Scopes = []string{}
		}
		tok.CreatedAt = parseTime(createdAt)
		if t := parseOptionalTime(lastUsed); !t.IsZero() {
			tok.LastUsedAt = &t
		}
		if t := parseOptionalTime(expiresAt); !t.IsZero() {
			tok.ExpiresAt = &t
		}
		if t := parseOptionalTime(revokedAt); !t.IsZero() {
			tok.RevokedAt = &t
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

func (s *Store) RevokeAPIToken(ctx context.Context, id int64, ownerUserID int64, allowAny bool) error {
	nowStr := formatTime(time.Now().UTC())
	var res sql.Result
	var err error
	if allowAny {
		res, err = s.db.ExecContext(ctx, `UPDATE api_tokens SET revoked_at = ? WHERE id = ? AND revoked_at = ''`, nowStr, id)
	} else {
		res, err = s.db.ExecContext(ctx, `UPDATE api_tokens SET revoked_at = ? WHERE id = ? AND user_id = ? AND revoked_at = ''`, nowStr, id, ownerUserID)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: api token %d", domain.ErrNotFound, id)
	}
	return nil
}
