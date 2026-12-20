package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/GeWuYou/mergerail/internal/identifier"
)

func rebuildUsers013(ctx context.Context, tx *sql.Tx, gen *v7Mapper, maps *migration013Maps) error {
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE users_v7 (
			`+uuidPKCol+`,
			username TEXT NOT NULL UNIQUE COLLATE NOCASE,
			display_name TEXT NOT NULL DEFAULT '',
			avatar_url TEXT NOT NULL DEFAULT '',
			email TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT 'gitea_oauth',
			external_id TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL DEFAULT 'viewer',
			disabled INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			last_login_at TEXT NOT NULL DEFAULT '',
			gitea_access_token_enc TEXT NOT NULL DEFAULT '',
			gitea_refresh_token_enc TEXT NOT NULL DEFAULT '',
			gitea_token_expires_at TEXT NOT NULL DEFAULT ''
		)`); err != nil {
		return err
	}

	type row struct {
		oldID                                                              int64
		username, displayName, avatarURL, email, source, externalID, role  string
		disabled                                                           int
		createdAt, updatedAt, lastLoginAt, accessEnc, refreshEnc, tokenExp string
	}
	var all []row
	if err := func() error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, username, display_name, avatar_url, email, source, external_id, role, disabled,
			       created_at, updated_at, last_login_at, gitea_access_token_enc, gitea_refresh_token_enc, gitea_token_expires_at
			FROM users ORDER BY id ASC`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.oldID, &r.username, &r.displayName, &r.avatarURL, &r.email, &r.source, &r.externalID, &r.role, &r.disabled,
				&r.createdAt, &r.updatedAt, &r.lastLoginAt, &r.accessEnc, &r.refreshEnc, &r.tokenExp); err != nil {
				return err
			}
			all = append(all, r)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	for _, r := range all {
		newID, err := gen.next(r.createdAt)
		if err != nil {
			return err
		}
		maps.users[r.oldID] = newID
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO users_v7 (
				id, username, display_name, avatar_url, email, source, external_id, role, disabled,
				created_at, updated_at, last_login_at, gitea_access_token_enc, gitea_refresh_token_enc, gitea_token_expires_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, r.username, r.displayName, r.avatarURL, r.email, r.source, r.externalID, r.role, r.disabled,
			r.createdAt, r.updatedAt, r.lastLoginAt, r.accessEnc, r.refreshEnc, r.tokenExp); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE users`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `ALTER TABLE users_v7 RENAME TO users`)
	return err
}

func rebuildAPITokens013(ctx context.Context, tx *sql.Tx, gen *v7Mapper, maps *migration013Maps) error {
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE api_tokens_v7 (
			`+uuidPKCol+`,
			name TEXT NOT NULL,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			role TEXT NOT NULL DEFAULT 'viewer',
			scopes_json TEXT NOT NULL DEFAULT '[]',
			token_prefix TEXT NOT NULL,
			token_hash TEXT NOT NULL UNIQUE,
			last_used_at TEXT NOT NULL DEFAULT '',
			expires_at TEXT NOT NULL DEFAULT '',
			revoked_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`); err != nil {
		return err
	}

	type row struct {
		oldID, oldUserID                                                        int64
		name, role, scopesJSON, tokenPrefix, tokenHash, lastUsed, exp, rev, crt string
	}
	var all []row
	if err := func() error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, name, user_id, role, scopes_json, token_prefix, token_hash, last_used_at, expires_at, revoked_at, created_at
			FROM api_tokens ORDER BY id ASC`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.oldID, &r.name, &r.oldUserID, &r.role, &r.scopesJSON, &r.tokenPrefix, &r.tokenHash, &r.lastUsed, &r.exp, &r.rev, &r.crt); err != nil {
				return err
			}
			all = append(all, r)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	for _, r := range all {
		userUUID, ok := maps.users[r.oldUserID]
		if !ok {
			return fmt.Errorf("api_tokens row %d references missing user %d", r.oldID, r.oldUserID)
		}
		newID, err := gen.next(r.crt)
		if err != nil {
			return err
		}
		maps.tokens[r.oldID] = newID
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO api_tokens_v7 (
				id, name, user_id, role, scopes_json, token_prefix, token_hash, last_used_at, expires_at, revoked_at, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, r.name, userUUID, r.role, r.scopesJSON, r.tokenPrefix, r.tokenHash, r.lastUsed, r.exp, r.rev, r.crt); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE api_tokens`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE api_tokens_v7 RENAME TO api_tokens`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_api_tokens_user ON api_tokens(user_id)`)
	return err
}

func rebuildUserPasskeys013(ctx context.Context, tx *sql.Tx, gen *v7Mapper, maps *migration013Maps) error {
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE user_passkeys_v7 (
			`+uuidPKCol+`,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			credential_id TEXT NOT NULL UNIQUE,
			public_key BLOB NOT NULL,
			attestation_type TEXT NOT NULL DEFAULT 'none',
			aaguid TEXT NOT NULL DEFAULT '',
			sign_count INTEGER NOT NULL DEFAULT 0,
			transports_json TEXT NOT NULL DEFAULT '[]',
			backup_eligible INTEGER NOT NULL DEFAULT 0,
			backup_state INTEGER NOT NULL DEFAULT 0,
			clone_warning INTEGER NOT NULL DEFAULT 0,
			credential_json TEXT NOT NULL DEFAULT '',
			last_used_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`); err != nil {
		return err
	}

	type row struct {
		oldID, oldUserID                                    int64
		name, credID, attType, aaguid, transports, credJSON string
		pubKey                                              []byte
		signCount, be, bs, cw                               int64
		lastUsed, crt                                       string
	}
	var all []row
	if err := func() error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, user_id, name, credential_id, public_key, attestation_type, aaguid,
			       sign_count, transports_json, backup_eligible, backup_state, clone_warning,
			       credential_json, last_used_at, created_at
			FROM user_passkeys ORDER BY id ASC`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.oldID, &r.oldUserID, &r.name, &r.credID, &r.pubKey, &r.attType, &r.aaguid,
				&r.signCount, &r.transports, &r.be, &r.bs, &r.cw, &r.credJSON, &r.lastUsed, &r.crt); err != nil {
				return err
			}
			all = append(all, r)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	for _, r := range all {
		userUUID, ok := maps.users[r.oldUserID]
		if !ok {
			return fmt.Errorf("user_passkeys row %d references missing user %d", r.oldID, r.oldUserID)
		}
		newID, err := gen.next(r.crt)
		if err != nil {
			return err
		}
		maps.passkeys[r.oldID] = newID
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_passkeys_v7 (
				id, user_id, name, credential_id, public_key, attestation_type, aaguid,
				sign_count, transports_json, backup_eligible, backup_state, clone_warning,
				credential_json, last_used_at, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, userUUID, r.name, r.credID, r.pubKey, r.attType, r.aaguid,
			r.signCount, r.transports, r.be, r.bs, r.cw, r.credJSON, r.lastUsed, r.crt); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE user_passkeys`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE user_passkeys_v7 RENAME TO user_passkeys`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_user_passkeys_user ON user_passkeys(user_id)`)
	return err
}

type authSessionRow013 struct {
	oldID, oldUserID, oldRotatedFrom                                                int64
	familyID, tokenHash, consumed, revoked, exp, ua, ip, crt, kind, client, cap, sc string
}

func rebuildAuthSessions013(ctx context.Context, tx *sql.Tx, gen *v7Mapper, maps *migration013Maps) error {
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE auth_sessions_v7 (
			`+uuidPKCol+`,
			family_id TEXT NOT NULL,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE,
			rotated_from_id TEXT REFERENCES auth_sessions(id),
			consumed_at TEXT NOT NULL DEFAULT '',
			revoked_at TEXT NOT NULL DEFAULT '',
			expires_at TEXT NOT NULL,
			user_agent TEXT NOT NULL DEFAULT '',
			ip TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			session_kind TEXT NOT NULL DEFAULT 'web',
			client_name TEXT NOT NULL DEFAULT '',
			role_cap TEXT NOT NULL DEFAULT '',
			scopes_json TEXT NOT NULL DEFAULT '[]'
		)`); err != nil {
		return err
	}

	all, err := loadLegacyAuthSessions013(ctx, tx)
	if err != nil {
		return err
	}
	if err := assignAuthSessionIDs013(all, gen, maps); err != nil {
		return err
	}
	if err := insertAuthSessions013(ctx, tx, all, maps); err != nil {
		return err
	}
	for _, ddl := range []string{
		`DROP TABLE auth_sessions`,
		`ALTER TABLE auth_sessions_v7 RENAME TO auth_sessions`,
		`CREATE INDEX IF NOT EXISTS idx_auth_sessions_family ON auth_sessions(family_id)`,
		`CREATE INDEX IF NOT EXISTS idx_auth_sessions_user ON auth_sessions(user_id)`,
	} {
		if _, err := tx.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}
	return nil
}

func loadLegacyAuthSessions013(ctx context.Context, tx *sql.Tx) ([]authSessionRow013, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, family_id, user_id, token_hash, rotated_from_id, consumed_at, revoked_at,
		       expires_at, user_agent, ip, created_at, session_kind, client_name, role_cap, scopes_json
		FROM auth_sessions ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []authSessionRow013
	for rows.Next() {
		var r authSessionRow013
		if err := rows.Scan(&r.oldID, &r.familyID, &r.oldUserID, &r.tokenHash, &r.oldRotatedFrom,
			&r.consumed, &r.revoked, &r.exp, &r.ua, &r.ip, &r.crt, &r.kind, &r.client, &r.cap, &r.sc); err != nil {
			return nil, err
		}
		all = append(all, r)
	}
	return all, rows.Err()
}

func assignAuthSessionIDs013(all []authSessionRow013, gen *v7Mapper, maps *migration013Maps) error {
	for _, r := range all {
		newID, err := gen.next(r.crt)
		if err != nil {
			return err
		}
		maps.sessions[r.oldID] = newID
		if _, seen := maps.families[r.familyID]; seen {
			continue
		}
		if identifier.ValidV7(r.familyID) {
			maps.families[r.familyID] = r.familyID
			continue
		}
		famUUID, err := gen.next(r.crt)
		if err != nil {
			return err
		}
		maps.families[r.familyID] = famUUID
	}
	return nil
}

func insertAuthSessions013(ctx context.Context, tx *sql.Tx, all []authSessionRow013, maps *migration013Maps) error {
	for _, r := range all {
		userUUID, ok := maps.users[r.oldUserID]
		if !ok {
			return fmt.Errorf("auth_sessions row %d references missing user %d", r.oldID, r.oldUserID)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO auth_sessions_v7 (
				id, family_id, user_id, token_hash, rotated_from_id, consumed_at, revoked_at,
				expires_at, user_agent, ip, created_at, session_kind, client_name, role_cap, scopes_json
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			maps.sessions[r.oldID], maps.families[r.familyID], userUUID, r.tokenHash,
			mapOptionalIntFK(r.oldRotatedFrom, maps.sessions),
			r.consumed, r.revoked, r.exp, r.ua, r.ip, r.crt, r.kind, r.client, r.cap, r.sc); err != nil {
			return err
		}
	}
	return nil
}

func rebuildCLIAuthRequests013(ctx context.Context, tx *sql.Tx, gen *v7Mapper, maps *migration013Maps) error {
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE cli_auth_requests_v7 (
			`+uuidPKCol+`,
			user_code TEXT NOT NULL UNIQUE,
			device_code_hash TEXT NOT NULL UNIQUE,
			code_challenge TEXT NOT NULL,
			loopback_uri TEXT NOT NULL DEFAULT '',
			client_name TEXT NOT NULL,
			requested_ip TEXT NOT NULL DEFAULT '',
			requested_preset TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			approved_user_id TEXT REFERENCES users(id),
			approved_role TEXT NOT NULL DEFAULT '',
			approved_scopes_json TEXT NOT NULL DEFAULT '[]',
			approved_expires_in_days INTEGER NOT NULL DEFAULT 0,
			auth_code_hash TEXT NOT NULL DEFAULT '',
			auth_code_expires_at TEXT NOT NULL DEFAULT '',
			expires_at TEXT NOT NULL,
			created_at TEXT NOT NULL,
			flow_kind TEXT NOT NULL DEFAULT 'cli',
			oauth_client_id TEXT NOT NULL DEFAULT '',
			oauth_state TEXT NOT NULL DEFAULT '',
			oauth_resource TEXT NOT NULL DEFAULT ''
		)`); err != nil {
		return err
	}

	type row struct {
		oldID, userCode, deviceHash, challenge, loopback, clientName, reqIP, preset, status string
		approvedUserID                                                                      int64
		approvedRole, approvedScopes                                                        string
		approvedExpDays                                                                     int
		authCodeHash, authCodeExp, expAt, crt, flowKind, oauthClient, oauthState, oauthRes  string
	}
	var all []row
	if err := func() error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, user_code, device_code_hash, code_challenge, loopback_uri, client_name,
			       requested_ip, requested_preset, status, approved_user_id, approved_role,
			       approved_scopes_json, approved_expires_in_days, auth_code_hash, auth_code_expires_at,
			       expires_at, created_at, flow_kind, oauth_client_id, oauth_state, oauth_resource
			FROM cli_auth_requests ORDER BY created_at ASC, id ASC`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.oldID, &r.userCode, &r.deviceHash, &r.challenge, &r.loopback, &r.clientName,
				&r.reqIP, &r.preset, &r.status, &r.approvedUserID, &r.approvedRole, &r.approvedScopes, &r.approvedExpDays,
				&r.authCodeHash, &r.authCodeExp, &r.expAt, &r.crt, &r.flowKind, &r.oauthClient, &r.oauthState, &r.oauthRes); err != nil {
				return err
			}
			all = append(all, r)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	for _, r := range all {
		newID := r.oldID
		if !identifier.ValidV7(newID) {
			var err error
			newID, err = gen.next(r.crt)
			if err != nil {
				return err
			}
		}
		maps.cliAuth[r.oldID] = newID
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO cli_auth_requests_v7 (
				id, user_code, device_code_hash, code_challenge, loopback_uri, client_name,
				requested_ip, requested_preset, status, approved_user_id, approved_role,
				approved_scopes_json, approved_expires_in_days, auth_code_hash, auth_code_expires_at,
				expires_at, created_at, flow_kind, oauth_client_id, oauth_state, oauth_resource
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, r.userCode, r.deviceHash, r.challenge, r.loopback, r.clientName,
			r.reqIP, r.preset, r.status, mapOptionalIntFK(r.approvedUserID, maps.users), r.approvedRole,
			r.approvedScopes, r.approvedExpDays, r.authCodeHash, r.authCodeExp,
			r.expAt, r.crt, r.flowKind, r.oauthClient, r.oauthState, r.oauthRes); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE cli_auth_requests`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE cli_auth_requests_v7 RENAME TO cli_auth_requests`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_cli_auth_requests_expires ON cli_auth_requests(expires_at)`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_cli_auth_requests_auth_code ON cli_auth_requests(auth_code_hash)`)
	return err
}
