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

// PruneOAuthClients deletes stale OAuth clients older than before and enforces the maxKeep cap,
// preferring to evict clients without active or recent authorization requests before evicting active clients.
func (s *Store) PruneOAuthClients(ctx context.Context, before time.Time, maxKeep int) error {
	now := time.Now().UTC()
	if !before.IsZero() {
		if _, err := s.db.ExecContext(ctx, `
			DELETE FROM oauth_clients
			WHERE last_used_at < ?
			  AND NOT EXISTS (
				SELECT 1 FROM cli_auth_requests r
				WHERE r.oauth_client_id = oauth_clients.client_id
				  AND r.status IN ('pending', 'approved')
				  AND r.expires_at > ?
			  )`, formatTime(before.UTC()), formatTime(now)); err != nil {
			return err
		}
	}
	if maxKeep > 0 {
		recentCutoff := before.UTC()
		if recentCutoff.IsZero() {
			recentCutoff = now.Add(-24 * time.Hour)
		}
		if _, err := s.db.ExecContext(ctx, `
			DELETE FROM oauth_clients
			WHERE client_id NOT IN (
				SELECT c.client_id
				FROM oauth_clients c
				ORDER BY
					CASE WHEN EXISTS (
						SELECT 1 FROM cli_auth_requests r
						WHERE r.oauth_client_id = c.client_id
						  AND (
							(r.status IN ('pending', 'approved') AND r.expires_at > ?)
							OR r.created_at >= ?
						  )
					) THEN 1 ELSE 0 END DESC,
					c.last_used_at DESC
				LIMIT ?
			)`, formatTime(now), formatTime(recentCutoff), maxKeep); err != nil {
			return err
		}
	}
	return nil
}
