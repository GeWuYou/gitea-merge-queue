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

// --- Service API Tokens ---

// CreateAPIToken inserts a new service API token record.
func (s *Store) CreateAPIToken(ctx context.Context, tok domain.APIToken) (domain.APIToken, error) {
	if tok.CreatedAt.IsZero() {
		tok.CreatedAt = time.Now().UTC()
	}
	scopesJSON, _ := json.Marshal(tok.Scopes)
	if len(tok.Scopes) == 0 {
		scopesJSON = []byte("[]")
	}
	allowedReposJSON := marshalStringSlice(tok.AllowedRepos)
	var expStr string
	if tok.ExpiresAt != nil && !tok.ExpiresAt.IsZero() {
		expStr = formatTime(*tok.ExpiresAt)
	}
	if strings.TrimSpace(tok.ID) == "" {
		newID, err := businessid.New()
		if err != nil {
			return domain.APIToken{}, err
		}
		tok.ID = newID
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO api_tokens (id, name, user_id, role, scopes_json, allowed_repos_json, token_prefix, token_hash, last_used_at, expires_at, revoked_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, '', ?, '', ?)`,
		tok.ID, tok.Name, tok.UserID, tok.Role, string(scopesJSON), allowedReposJSON, tok.TokenPrefix, tok.TokenHash, expStr, formatTime(tok.CreatedAt)); err != nil {
		return domain.APIToken{}, err
	}
	if tok.AllowedRepos == nil {
		tok.AllowedRepos = []string{}
	}
	return tok, nil
}

func scanAPIToken(scanner interface{ Scan(...any) error }, includeHash bool) (*domain.APIToken, error) {
	var tok domain.APIToken
	var scopesRaw, allowedReposRaw, lastUsed, expiresAt, revokedAt, createdAt string
	var err error
	if includeHash {
		err = scanner.Scan(
			&tok.ID, &tok.Name, &tok.UserID, &tok.Username, &tok.Role,
			&scopesRaw, &allowedReposRaw, &tok.TokenPrefix, &tok.TokenHash,
			&lastUsed, &expiresAt, &revokedAt, &createdAt,
		)
	} else {
		err = scanner.Scan(
			&tok.ID, &tok.Name, &tok.UserID, &tok.Username, &tok.Role,
			&scopesRaw, &allowedReposRaw, &tok.TokenPrefix,
			&lastUsed, &expiresAt, &revokedAt, &createdAt,
		)
	}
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
	tok.AllowedRepos = unmarshalStringSlice(allowedReposRaw)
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

// FindAPITokenByHash returns the API token matching tokenHash, or nil when not found.
func (s *Store) FindAPITokenByHash(ctx context.Context, tokenHash string) (*domain.APIToken, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT t.id, t.name, t.user_id, u.username, t.role, t.scopes_json, t.allowed_repos_json, t.token_prefix, t.token_hash, t.last_used_at, t.expires_at, t.revoked_at, t.created_at
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = ? LIMIT 1`, tokenHash)
	return scanAPIToken(row, true)
}

// FindAPITokenByID returns the API token matching id, or nil when not found.
func (s *Store) FindAPITokenByID(ctx context.Context, id string) (*domain.APIToken, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT t.id, t.name, t.user_id, u.username, t.role, t.scopes_json, t.allowed_repos_json, t.token_prefix, t.token_hash, t.last_used_at, t.expires_at, t.revoked_at, t.created_at
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.id = ? LIMIT 1`, strings.TrimSpace(id))
	return scanAPIToken(row, true)
}

// TouchAPIToken updates the last_used_at timestamp for the given token ID.
func (s *Store) TouchAPIToken(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, formatTime(at.UTC()), id)
	return err
}

// ListAPITokens returns service API tokens, optionally filtered to a single userID.
func (s *Store) ListAPITokens(ctx context.Context, userID string) ([]domain.APIToken, error) {
	query := `
		SELECT t.id, t.name, t.user_id, u.username, t.role, t.scopes_json, t.allowed_repos_json, t.token_prefix, t.last_used_at, t.expires_at, t.revoked_at, t.created_at
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id`
	var args []any
	if strings.TrimSpace(userID) != "" {
		query += ` WHERE t.user_id = ?`
		args = append(args, userID)
	}
	query += ` ORDER BY t.created_at DESC, t.id DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.APIToken, 0)
	for rows.Next() {
		tok, scanErr := scanAPIToken(rows, false)
		if scanErr != nil {
			return nil, scanErr
		}
		if tok != nil {
			out = append(out, *tok)
		}
	}
	return out, rows.Err()
}

// RevokeAPIToken marks an API token revoked, enforcing ownership unless allowAny is true.
func (s *Store) RevokeAPIToken(ctx context.Context, id string, ownerUserID string, allowAny bool) error {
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
		return fmt.Errorf("%w: api token %s", domain.ErrNotFound, id)
	}
	return nil
}
