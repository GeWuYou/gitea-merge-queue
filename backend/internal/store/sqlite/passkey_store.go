package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

// TouchUserLastLogin updates a user's last_login_at and updated_at timestamps.
func (s *Store) TouchUserLastLogin(ctx context.Context, userID string, at time.Time) error {
	ts := formatTime(at.UTC())
	_, err := s.db.ExecContext(ctx, `UPDATE users SET last_login_at = ?, updated_at = ? WHERE id = ?`, ts, ts, userID)
	return err
}

// CreatePasskey persists a newly registered WebAuthn passkey credential.
func (s *Store) CreatePasskey(ctx context.Context, pk domain.PasskeyCredential) (domain.PasskeyCredential, error) {
	if pk.CreatedAt.IsZero() {
		pk.CreatedAt = time.Now().UTC()
	}
	if strings.TrimSpace(pk.ID) == "" {
		newID, err := businessid.New()
		if err != nil {
			return domain.PasskeyCredential{}, err
		}
		pk.ID = newID
	}
	transports := pk.Transports
	if transports == nil {
		transports = []string{}
	}
	transportsJSON, _ := json.Marshal(transports)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_passkeys (
			id, user_id, name, credential_id, public_key, attestation_type, aaguid,
			sign_count, transports_json, backup_eligible, backup_state, clone_warning,
			credential_json, last_used_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?)`,
		pk.ID, pk.UserID, pk.Name, pk.CredentialID, pk.PublicKey, pk.AttestationType, pk.AAGUID,
		pk.SignCount, string(transportsJSON), boolToInt(pk.BackupEligible), boolToInt(pk.BackupState), boolToInt(pk.CloneWarning),
		pk.CredentialJSON, formatTime(pk.CreatedAt))
	if err != nil {
		return domain.PasskeyCredential{}, err
	}
	pk.Transports = transports
	if pk.Username == "" {
		if u, uErr := s.GetUserByID(ctx, pk.UserID); uErr == nil && u != nil {
			pk.Username = u.Username
		}
	}
	return pk, nil
}

// GetPasskeyByCredentialID returns the passkey matching credentialID, or nil when not found.
func (s *Store) GetPasskeyByCredentialID(ctx context.Context, credentialID string) (*domain.PasskeyCredential, error) {
	var pk domain.PasskeyCredential
	var transportsRaw, lastUsed, createdAt string
	var beInt, bsInt, cwInt int
	err := s.db.QueryRowContext(ctx, `
		SELECT p.id, p.user_id, u.username, p.name, p.credential_id, p.public_key, p.attestation_type, p.aaguid,
		       p.sign_count, p.transports_json, p.backup_eligible, p.backup_state, p.clone_warning,
		       p.credential_json, p.last_used_at, p.created_at
		FROM user_passkeys p
		JOIN users u ON u.id = p.user_id
		WHERE p.credential_id = ? LIMIT 1`, credentialID).Scan(
		&pk.ID, &pk.UserID, &pk.Username, &pk.Name, &pk.CredentialID, &pk.PublicKey, &pk.AttestationType, &pk.AAGUID,
		&pk.SignCount, &transportsRaw, &beInt, &bsInt, &cwInt, &pk.CredentialJSON, &lastUsed, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hydratePasskey(&pk, transportsRaw, beInt, bsInt, cwInt, lastUsed, createdAt)
	return &pk, nil
}

// ListPasskeys returns registered passkey credentials, optionally filtered by userID.
func (s *Store) ListPasskeys(ctx context.Context, userID string) ([]domain.PasskeyCredential, error) {
	query := `
		SELECT p.id, p.user_id, u.username, p.name, p.credential_id, p.public_key, p.attestation_type, p.aaguid,
		       p.sign_count, p.transports_json, p.backup_eligible, p.backup_state, p.clone_warning,
		       p.credential_json, p.last_used_at, p.created_at
		FROM user_passkeys p
		JOIN users u ON u.id = p.user_id`
	var args []any
	if strings.TrimSpace(userID) != "" {
		query += ` WHERE p.user_id = ?`
		args = append(args, userID)
	}
	query += ` ORDER BY p.created_at DESC, p.id DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]domain.PasskeyCredential, 0)
	for rows.Next() {
		var pk domain.PasskeyCredential
		var transportsRaw, lastUsed, createdAt string
		var beInt, bsInt, cwInt int
		if err := rows.Scan(
			&pk.ID, &pk.UserID, &pk.Username, &pk.Name, &pk.CredentialID, &pk.PublicKey, &pk.AttestationType, &pk.AAGUID,
			&pk.SignCount, &transportsRaw, &beInt, &bsInt, &cwInt, &pk.CredentialJSON, &lastUsed, &createdAt,
		); err != nil {
			return nil, err
		}
		hydratePasskey(&pk, transportsRaw, beInt, bsInt, cwInt, lastUsed, createdAt)
		out = append(out, pk)
	}
	return out, rows.Err()
}

// CountPasskeys returns the number of passkey credentials belonging to active users.
func (s *Store) CountPasskeys(ctx context.Context) (int, error) {
	var cnt int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(1)
		FROM user_passkeys p
		JOIN users u ON u.id = p.user_id
		WHERE u.disabled = 0`).Scan(&cnt)
	return cnt, err
}

// UpdatePasskeyUsage records updated authenticator counters and flags after a passkey login.
func (s *Store) UpdatePasskeyUsage(
	ctx context.Context,
	id string,
	signCount uint32,
	backupEligible, backupState, cloneWarning bool,
	credentialJSON string,
	usedAt time.Time,
) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE user_passkeys
		SET sign_count = ?, backup_eligible = ?, backup_state = ?, clone_warning = ?, credential_json = ?, last_used_at = ?
		WHERE id = ?`,
		signCount, boolToInt(backupEligible), boolToInt(backupState), boolToInt(cloneWarning),
		credentialJSON, formatTime(usedAt.UTC()), id)
	return err
}

// RenamePasskey updates a passkey's display name, enforcing ownership unless allowAny is true.
func (s *Store) RenamePasskey(ctx context.Context, id string, ownerUserID string, allowAny bool, name string) (domain.PasskeyCredential, error) {
	name = strings.TrimSpace(name)
	var res sql.Result
	var err error
	if allowAny {
		res, err = s.db.ExecContext(ctx, `UPDATE user_passkeys SET name = ? WHERE id = ?`, name, id)
	} else {
		res, err = s.db.ExecContext(ctx, `UPDATE user_passkeys SET name = ? WHERE id = ? AND user_id = ?`, name, id, ownerUserID)
	}
	if err != nil {
		return domain.PasskeyCredential{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.PasskeyCredential{}, fmt.Errorf("%w: passkey %s", domain.ErrNotFound, id)
	}
	var pk domain.PasskeyCredential
	var transportsRaw, lastUsed, createdAt string
	var beInt, bsInt, cwInt int
	err = s.db.QueryRowContext(ctx, `
		SELECT p.id, p.user_id, u.username, p.name, p.credential_id, p.public_key, p.attestation_type, p.aaguid,
		       p.sign_count, p.transports_json, p.backup_eligible, p.backup_state, p.clone_warning,
		       p.credential_json, p.last_used_at, p.created_at
		FROM user_passkeys p
		JOIN users u ON u.id = p.user_id
		WHERE p.id = ? LIMIT 1`, id).Scan(
		&pk.ID, &pk.UserID, &pk.Username, &pk.Name, &pk.CredentialID, &pk.PublicKey, &pk.AttestationType, &pk.AAGUID,
		&pk.SignCount, &transportsRaw, &beInt, &bsInt, &cwInt, &pk.CredentialJSON, &lastUsed, &createdAt)
	if err != nil {
		return domain.PasskeyCredential{}, err
	}
	hydratePasskey(&pk, transportsRaw, beInt, bsInt, cwInt, lastUsed, createdAt)
	return pk, nil
}

// DeletePasskey removes a passkey credential, enforcing ownership unless allowAny is true.
func (s *Store) DeletePasskey(ctx context.Context, id string, ownerUserID string, allowAny bool) error {
	var res sql.Result
	var err error
	if allowAny {
		res, err = s.db.ExecContext(ctx, `DELETE FROM user_passkeys WHERE id = ?`, id)
	} else {
		res, err = s.db.ExecContext(ctx, `DELETE FROM user_passkeys WHERE id = ? AND user_id = ?`, id, ownerUserID)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: passkey %s", domain.ErrNotFound, id)
	}
	return nil
}

func hydratePasskey(pk *domain.PasskeyCredential, transportsRaw string, beInt, bsInt, cwInt int, lastUsed, createdAt string) {
	_ = json.Unmarshal([]byte(transportsRaw), &pk.Transports)
	if pk.Transports == nil {
		pk.Transports = []string{}
	}
	pk.BackupEligible = beInt != 0
	pk.BackupState = bsInt != 0
	pk.CloneWarning = cwInt != 0
	pk.CreatedAt = parseTime(createdAt)
	if t := parseOptionalTime(lastUsed); !t.IsZero() {
		pk.LastUsedAt = &t
	}
}
