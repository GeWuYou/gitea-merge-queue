package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

const cliAuthRequestSelectCols = `
	id, user_code, device_code_hash, code_challenge, loopback_uri,
	flow_kind, oauth_client_id, oauth_state, oauth_resource,
	client_name, requested_ip, requested_preset, status,
	approved_user_id, approved_role, approved_scopes_json, allowed_repos_json, approved_expires_in_days,
	auth_code_hash, auth_code_expires_at, expires_at, created_at`

func scanCLIAuthRequestRow(scanner interface{ Scan(...any) error }) (*domain.CLIAuthRequest, error) {
	var r domain.CLIAuthRequest
	var approvedUserID sql.NullString
	var statusStr, scopesRaw, allowedReposRaw, authCodeExp, expStr, createdStr string
	if err := scanner.Scan(
		&r.ID, &r.UserCode, &r.DeviceCodeHash, &r.CodeChallenge, &r.LoopbackURI,
		&r.FlowKind, &r.OAuthClientID, &r.OAuthState, &r.OAuthResource,
		&r.ClientName, &r.RequestedIP, &r.RequestedPreset, &statusStr,
		&approvedUserID, &r.ApprovedRole, &scopesRaw, &allowedReposRaw, &r.ApprovedExpiresDays,
		&r.AuthCodeHash, &authCodeExp, &expStr, &createdStr,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	r.ApprovedUserID = approvedUserID.String
	if r.FlowKind == "" {
		r.FlowKind = "cli"
	}
	r.Status = domain.CLIAuthRequestStatus(statusStr)
	r.ApprovedScopes = unmarshalStringSlice(scopesRaw)
	r.AllowedRepos = unmarshalStringSlice(allowedReposRaw)
	r.AuthCodeExpiresAt = parseOptionalTime(authCodeExp)
	r.ExpiresAt = parseTime(expStr)
	r.CreatedAt = parseTime(createdStr)
	return &r, nil
}

// CreateCLIAuthRequest persists a new pending CLI or MCP OAuth authorization request.
func (s *Store) CreateCLIAuthRequest(ctx context.Context, req domain.CLIAuthRequest) (domain.CLIAuthRequest, error) {
	if req.CreatedAt.IsZero() {
		req.CreatedAt = time.Now().UTC()
	}
	if req.Status == "" {
		req.Status = domain.CLIAuthStatusPending
	}
	if req.FlowKind == "" {
		req.FlowKind = "cli"
	}
	if strings.TrimSpace(req.ID) == "" {
		newID, err := businessid.New()
		if err != nil {
			return domain.CLIAuthRequest{}, err
		}
		req.ID = newID
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cli_auth_requests (
			id, user_code, device_code_hash, code_challenge, loopback_uri,
			flow_kind, oauth_client_id, oauth_state, oauth_resource,
			client_name, requested_ip, requested_preset, status,
			approved_user_id, approved_role, approved_scopes_json, allowed_repos_json, approved_expires_in_days,
			auth_code_hash, auth_code_expires_at, expires_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		req.ID, req.UserCode, req.DeviceCodeHash, req.CodeChallenge, req.LoopbackURI,
		req.FlowKind, req.OAuthClientID, req.OAuthState, req.OAuthResource,
		req.ClientName, req.RequestedIP, req.RequestedPreset, string(req.Status),
		nullIfEmpty(req.ApprovedUserID), req.ApprovedRole, marshalStringSlice(req.ApprovedScopes), marshalStringSlice(req.AllowedRepos), req.ApprovedExpiresDays,
		req.AuthCodeHash, formatOptionalTime(req.AuthCodeExpiresAt),
		formatTime(req.ExpiresAt), formatTime(req.CreatedAt))
	if err != nil {
		return domain.CLIAuthRequest{}, err
	}
	return req, nil
}

// GetCLIAuthRequestByID looks up a CLI authorization request by ID.
func (s *Store) GetCLIAuthRequestByID(ctx context.Context, id string) (*domain.CLIAuthRequest, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+cliAuthRequestSelectCols+` FROM cli_auth_requests WHERE id = ? LIMIT 1`, id)
	return scanCLIAuthRequestRow(row)
}

// GetCLIAuthRequestByDeviceHash looks up a CLI authorization request by device code hash.
func (s *Store) GetCLIAuthRequestByDeviceHash(ctx context.Context, deviceCodeHash string) (*domain.CLIAuthRequest, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+cliAuthRequestSelectCols+` FROM cli_auth_requests WHERE device_code_hash = ? LIMIT 1`, deviceCodeHash)
	return scanCLIAuthRequestRow(row)
}

// GetCLIAuthRequestByAuthCodeHash looks up a CLI authorization request by authorization code hash.
func (s *Store) GetCLIAuthRequestByAuthCodeHash(ctx context.Context, authCodeHash string) (*domain.CLIAuthRequest, error) {
	if authCodeHash == "" {
		return nil, nil
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT `+cliAuthRequestSelectCols+` FROM cli_auth_requests WHERE auth_code_hash = ? LIMIT 1`, authCodeHash)
	return scanCLIAuthRequestRow(row)
}

// ApproveCLIAuthRequest atomically approves a pending unexpired CLI authorization request.
func (s *Store) ApproveCLIAuthRequest(
	ctx context.Context,
	id string,
	userID string,
	role string,
	scopes []string,
	expiresInDays int,
	authCodeHash string,
	authCodeExpiresAt time.Time,
) (domain.CLIAuthRequest, error) {
	return s.ApproveCLIAuthRequestWithRepos(ctx, id, userID, role, scopes, nil, expiresInDays, authCodeHash, authCodeExpiresAt)
}

// ApproveCLIAuthRequestWithRepos atomically approves a pending unexpired CLI authorization request
// including optional repository glob restrictions.
func (s *Store) ApproveCLIAuthRequestWithRepos(
	ctx context.Context,
	id string,
	userID string,
	role string,
	scopes []string,
	allowedRepos []string,
	expiresInDays int,
	authCodeHash string,
	authCodeExpiresAt time.Time,
) (domain.CLIAuthRequest, error) {
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.CLIAuthRequest{}, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		UPDATE cli_auth_requests
		SET status = 'approved',
		    approved_user_id = ?,
		    approved_role = ?,
		    approved_scopes_json = ?,
		    allowed_repos_json = ?,
		    approved_expires_in_days = ?,
		    auth_code_hash = ?,
		    auth_code_expires_at = ?
		WHERE id = ? AND status = 'pending' AND expires_at > ?`,
		nullIfEmpty(userID), role, marshalStringSlice(scopes), marshalStringSlice(allowedRepos), expiresInDays,
		authCodeHash, formatOptionalTime(authCodeExpiresAt),
		id, formatTime(now))
	if err != nil {
		return domain.CLIAuthRequest{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		existing, qErr := scanCLIAuthRequestRow(tx.QueryRowContext(ctx,
			`SELECT `+cliAuthRequestSelectCols+` FROM cli_auth_requests WHERE id = ? LIMIT 1`, id))
		if qErr != nil {
			return domain.CLIAuthRequest{}, qErr
		}
		if existing == nil {
			return domain.CLIAuthRequest{}, fmt.Errorf("%w: cli auth request %s", domain.ErrNotFound, id)
		}
		if existing.Status == domain.CLIAuthStatusPending && now.After(existing.ExpiresAt) {
			_, _ = tx.ExecContext(ctx, `UPDATE cli_auth_requests SET status = 'expired' WHERE id = ? AND status = 'pending'`, id)
			_ = tx.Commit()
			return domain.CLIAuthRequest{}, fmt.Errorf("%w: cli auth request expired", domain.ErrVersionConflict)
		}
		return domain.CLIAuthRequest{}, fmt.Errorf("%w: cli auth request already %s", domain.ErrVersionConflict, existing.Status)
	}

	updated, err := scanCLIAuthRequestRow(tx.QueryRowContext(ctx,
		`SELECT `+cliAuthRequestSelectCols+` FROM cli_auth_requests WHERE id = ? LIMIT 1`, id))
	if err != nil || updated == nil {
		return domain.CLIAuthRequest{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.CLIAuthRequest{}, err
	}
	return *updated, nil
}

// DenyCLIAuthRequest atomically marks a pending unexpired CLI authorization request as denied.
func (s *Store) DenyCLIAuthRequest(ctx context.Context, id string) error {
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		UPDATE cli_auth_requests
		SET status = 'denied'
		WHERE id = ? AND status = 'pending' AND expires_at > ?`,
		id, formatTime(now))
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		existing, qErr := scanCLIAuthRequestRow(tx.QueryRowContext(ctx,
			`SELECT `+cliAuthRequestSelectCols+` FROM cli_auth_requests WHERE id = ? LIMIT 1`, id))
		if qErr != nil {
			return qErr
		}
		if existing == nil {
			return fmt.Errorf("%w: cli auth request %s", domain.ErrNotFound, id)
		}
		if existing.Status == domain.CLIAuthStatusPending && now.After(existing.ExpiresAt) {
			_, _ = tx.ExecContext(ctx, `UPDATE cli_auth_requests SET status = 'expired' WHERE id = ? AND status = 'pending'`, id)
			_ = tx.Commit()
			return fmt.Errorf("%w: cli auth request expired", domain.ErrVersionConflict)
		}
		return fmt.Errorf("%w: cli auth request already %s", domain.ErrVersionConflict, existing.Status)
	}
	return tx.Commit()
}

// ConsumeCLIAuthRequest atomically transitions an approved CLI authorization request to consumed.
func (s *Store) ConsumeCLIAuthRequest(ctx context.Context, id string) (domain.CLIAuthRequest, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.CLIAuthRequest{}, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		UPDATE cli_auth_requests
		SET status = 'consumed'
		WHERE id = ? AND status = 'approved'`, id)
	if err != nil {
		return domain.CLIAuthRequest{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return domain.CLIAuthRequest{}, domain.ErrUnauthorized
	}
	updated, err := scanCLIAuthRequestRow(tx.QueryRowContext(ctx,
		`SELECT `+cliAuthRequestSelectCols+` FROM cli_auth_requests WHERE id = ? LIMIT 1`, id))
	if err != nil || updated == nil {
		return domain.CLIAuthRequest{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.CLIAuthRequest{}, err
	}
	return *updated, nil
}

// PruneExpiredCLIAuthRequests deletes CLI authorization requests expired before the cutoff.
func (s *Store) PruneExpiredCLIAuthRequests(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM cli_auth_requests WHERE expires_at < ?`, formatTime(before.UTC()))
	return err
}
