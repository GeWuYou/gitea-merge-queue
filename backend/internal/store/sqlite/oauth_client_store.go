package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

// CreateOAuthClient registers a dynamically created OAuth client.
func (s *Store) CreateOAuthClient(ctx context.Context, client domain.OAuthClient) (domain.OAuthClient, error) {
	now := time.Now().UTC()
	if client.CreatedAt.IsZero() {
		client.CreatedAt = now
	}
	if client.LastUsedAt.IsZero() {
		client.LastUsedAt = client.CreatedAt
	}
	if strings.TrimSpace(client.TokenEndpointAuthMethod) == "" {
		client.TokenEndpointAuthMethod = "none"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO oauth_clients (
			client_id, client_name, redirect_uris_json, token_endpoint_auth_method, created_at, last_used_at
		) VALUES (?, ?, ?, ?, ?, ?)`,
		client.ClientID,
		client.ClientName,
		marshalStringSlice(client.RedirectURIs),
		client.TokenEndpointAuthMethod,
		formatTime(client.CreatedAt),
		formatTime(client.LastUsedAt),
	)
	if err != nil {
		return domain.OAuthClient{}, err
	}
	return client, nil
}

// GetOAuthClientByID looks up a registered OAuth client by client_id.
func (s *Store) GetOAuthClientByID(ctx context.Context, clientID string) (*domain.OAuthClient, error) {
	var c domain.OAuthClient
	var urisRaw, createdStr, lastUsedStr string
	err := s.db.QueryRowContext(ctx, `
		SELECT client_id, client_name, redirect_uris_json, token_endpoint_auth_method, created_at, last_used_at
		FROM oauth_clients WHERE client_id = ? LIMIT 1`, clientID,
	).Scan(&c.ClientID, &c.ClientName, &urisRaw, &c.TokenEndpointAuthMethod, &createdStr, &lastUsedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.RedirectURIs = unmarshalStringSlice(urisRaw)
	c.CreatedAt = parseTime(createdStr)
	c.LastUsedAt = parseTime(lastUsedStr)
	return &c, nil
}

// TouchOAuthClient updates the last_used_at timestamp for an OAuth client.
func (s *Store) TouchOAuthClient(ctx context.Context, clientID string, at time.Time) error {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE oauth_clients SET last_used_at = ? WHERE client_id = ?`, formatTime(at.UTC()), clientID)
	return err
}

// PruneOAuthClients deletes stale OAuth clients older than before and enforces the maxKeep cap.
func (s *Store) PruneOAuthClients(ctx context.Context, before time.Time, maxKeep int) error {
	if !before.IsZero() {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM oauth_clients WHERE last_used_at < ?`, formatTime(before.UTC())); err != nil {
			return err
		}
	}
	if maxKeep > 0 {
		if _, err := s.db.ExecContext(ctx, `
			DELETE FROM oauth_clients
			WHERE client_id NOT IN (
				SELECT client_id FROM oauth_clients ORDER BY last_used_at DESC LIMIT ?
			)`, maxKeep); err != nil {
			return err
		}
	}
	return nil
}
