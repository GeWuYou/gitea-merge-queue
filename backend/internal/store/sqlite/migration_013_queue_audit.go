package sqlite

import (
	"context"
	"database/sql"
)

func rebuildQueueBatches013(ctx context.Context, tx *sql.Tx, gen *v7Mapper, maps *migration013Maps) error {
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE queue_batches_v7 (
			`+uuidPKCol+`,
			repo_full_name TEXT NOT NULL,
			base_branch TEXT NOT NULL,
			base_sha TEXT NOT NULL DEFAULT '',
			batch_branch TEXT NOT NULL DEFAULT '',
			batch_pr_number INTEGER NOT NULL DEFAULT 0,
			batch_pr_url TEXT NOT NULL DEFAULT '',
			batch_head_sha TEXT NOT NULL DEFAULT '',
			state TEXT NOT NULL,
			member_prs_json TEXT NOT NULL DEFAULT '[]',
			member_commits_json TEXT NOT NULL DEFAULT '{}',
			last_error TEXT NOT NULL DEFAULT '',
			last_ci_summary TEXT NOT NULL DEFAULT '',
			last_ci_url TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			state_entered_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			completed_at TEXT NOT NULL DEFAULT '',
			ci_observation_json TEXT NOT NULL DEFAULT '',
			parent_batch_id TEXT REFERENCES queue_batches(id),
			train_position INTEGER NOT NULL DEFAULT 0
		)`); err != nil {
		return err
	}

	type row struct {
		oldID, oldParentID                                                      int64
		repo, baseBranch, baseSHA, batchBranch, batchPRURL, batchHeadSHA, state string
		batchPRNum, trainPos                                                    int
		membersJSON, commitsJSON, lastErr, lastCISum, lastCIURL                 string
		crt, stateEntered, upd, comp, ciObs                                     string
	}
	var all []row
	if err := func() error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, repo_full_name, base_branch, base_sha, batch_branch, batch_pr_number, batch_pr_url,
			       batch_head_sha, state, member_prs_json, member_commits_json, last_error, last_ci_summary,
			       last_ci_url, created_at, state_entered_at, updated_at, completed_at, ci_observation_json,
			       parent_batch_id, train_position
			FROM queue_batches ORDER BY id ASC`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.oldID, &r.repo, &r.baseBranch, &r.baseSHA, &r.batchBranch, &r.batchPRNum, &r.batchPRURL,
				&r.batchHeadSHA, &r.state, &r.membersJSON, &r.commitsJSON, &r.lastErr, &r.lastCISum,
				&r.lastCIURL, &r.crt, &r.stateEntered, &r.upd, &r.comp, &r.ciObs, &r.oldParentID, &r.trainPos); err != nil {
				return err
			}
			all = append(all, r)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	for _, r := range all {
		newID, err := gen.next(r.crt)
		if err != nil {
			return err
		}
		maps.batches[r.oldID] = newID
	}

	for _, r := range all {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO queue_batches_v7 (
				id, repo_full_name, base_branch, base_sha, batch_branch, batch_pr_number, batch_pr_url,
				batch_head_sha, state, member_prs_json, member_commits_json, last_error, last_ci_summary,
				last_ci_url, created_at, state_entered_at, updated_at, completed_at, ci_observation_json,
				parent_batch_id, train_position
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			maps.batches[r.oldID], r.repo, r.baseBranch, r.baseSHA, r.batchBranch, r.batchPRNum, r.batchPRURL,
			r.batchHeadSHA, r.state, r.membersJSON, r.commitsJSON, r.lastErr, r.lastCISum,
			r.lastCIURL, r.crt, r.stateEntered, r.upd, r.comp, r.ciObs,
			mapOptionalIntFK(r.oldParentID, maps.batches), r.trainPos); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE queue_batches`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE queue_batches_v7 RENAME TO queue_batches`); err != nil {
		return err
	}
	for _, ddl := range []string{
		`CREATE INDEX IF NOT EXISTS idx_queue_batches_repo_state ON queue_batches(repo_full_name, state)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_queue_batches_active_pos ON queue_batches(repo_full_name, base_branch, train_position) WHERE state IN ('BUILDING', 'WAITING_CI', 'MERGING')`,
		`CREATE INDEX IF NOT EXISTS idx_queue_batches_created_at ON queue_batches(created_at)`,
	} {
		if _, err := tx.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}
	return nil
}

type queueItemRow013 struct {
	oldID, oldBatchID                                                        int64
	prNum, prioWeight, pushCnt, conflictCnt, updateCnt, mergedQ, forceSerial int
	repo, baseBranch, headBranch, headSHA, baseSHA, botSHA                   string
	title, author, htmlURL, state, prioLabel, depsJSON                       string
	lastErr, lastCISum, lastCIURL, enqAt, stateAt, updAt                     string
	promAt, ciStartAt, compAt, ejectCat, mergeMethod, ciObs                  string
}

func rebuildQueueItems013(ctx context.Context, tx *sql.Tx, gen *v7Mapper, maps *migration013Maps) error {
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE queue_items_v7 (
			`+uuidPKCol+`,
			repo_full_name TEXT NOT NULL,
			pr_number INTEGER NOT NULL,
			base_branch TEXT NOT NULL,
			head_branch TEXT NOT NULL,
			head_sha TEXT NOT NULL,
			base_sha TEXT NOT NULL DEFAULT '',
			bot_updated_sha TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL,
			author TEXT NOT NULL DEFAULT '',
			html_url TEXT NOT NULL DEFAULT '',
			state TEXT NOT NULL,
			priority_weight INTEGER NOT NULL DEFAULT 50,
			priority_label TEXT NOT NULL DEFAULT '',
			depends_on_json TEXT NOT NULL DEFAULT '[]',
			author_push_count INTEGER NOT NULL DEFAULT 0,
			conflict_check_count INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			last_ci_summary TEXT NOT NULL DEFAULT '',
			last_ci_url TEXT NOT NULL DEFAULT '',
			enqueued_at TEXT NOT NULL,
			state_entered_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			promoted_at TEXT NOT NULL DEFAULT '',
			ci_started_at TEXT NOT NULL DEFAULT '',
			completed_at TEXT NOT NULL DEFAULT '',
			branch_update_count INTEGER NOT NULL DEFAULT 0,
			eject_category TEXT NOT NULL DEFAULT '',
			merged_by_queue INTEGER NOT NULL DEFAULT 0,
			batch_id TEXT REFERENCES queue_batches(id),
			force_serial INTEGER NOT NULL DEFAULT 0,
			merge_attempt_method TEXT NOT NULL DEFAULT '',
			ci_observation_json TEXT NOT NULL DEFAULT ''
		)`); err != nil {
		return err
	}

	all, err := loadLegacyQueueItems013(ctx, tx)
	if err != nil {
		return err
	}
	if err := insertQueueItems013(ctx, tx, all, gen, maps); err != nil {
		return err
	}
	for _, ddl := range []string{
		`DROP TABLE queue_items`,
		`ALTER TABLE queue_items_v7 RENAME TO queue_items`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_queue_items_open_pr ON queue_items(repo_full_name, pr_number) WHERE state IN ('QUEUED', 'WAITING_DEP', 'CHECKING_HEAD', 'UPDATING', 'AUTO_RESOLVE', 'WAITING_CI', 'MERGING')`,
		`CREATE INDEX IF NOT EXISTS idx_queue_items_repo_state ON queue_items(repo_full_name, state)`,
		`CREATE INDEX IF NOT EXISTS idx_queue_items_state_updated ON queue_items(state, updated_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_queue_items_completed ON queue_items(completed_at DESC) WHERE state IN ('MERGED', 'EJECTED', 'REMOVED')`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_queue_items_single_active_serial_head ON queue_items(repo_full_name, base_branch) WHERE batch_id IS NULL AND state IN ('CHECKING_HEAD', 'UPDATING', 'AUTO_RESOLVE', 'WAITING_CI', 'MERGING')`,
		`CREATE INDEX IF NOT EXISTS idx_queue_items_batch_id ON queue_items(batch_id) WHERE batch_id IS NOT NULL`,
	} {
		if _, err := tx.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}
	return nil
}

func loadLegacyQueueItems013(ctx context.Context, tx *sql.Tx) ([]queueItemRow013, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, repo_full_name, pr_number, base_branch, head_branch, head_sha, base_sha, bot_updated_sha,
		       title, author, html_url, state, priority_weight, priority_label, depends_on_json,
		       author_push_count, conflict_check_count, last_error, last_ci_summary, last_ci_url,
		       enqueued_at, state_entered_at, updated_at, promoted_at, ci_started_at, completed_at,
		       branch_update_count, eject_category, merged_by_queue, batch_id, force_serial,
		       merge_attempt_method, ci_observation_json
		FROM queue_items ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []queueItemRow013
	for rows.Next() {
		var r queueItemRow013
		if err := rows.Scan(&r.oldID, &r.repo, &r.prNum, &r.baseBranch, &r.headBranch, &r.headSHA, &r.baseSHA, &r.botSHA,
			&r.title, &r.author, &r.htmlURL, &r.state, &r.prioWeight, &r.prioLabel, &r.depsJSON,
			&r.pushCnt, &r.conflictCnt, &r.lastErr, &r.lastCISum, &r.lastCIURL,
			&r.enqAt, &r.stateAt, &r.updAt, &r.promAt, &r.ciStartAt, &r.compAt,
			&r.updateCnt, &r.ejectCat, &r.mergedQ, &r.oldBatchID, &r.forceSerial,
			&r.mergeMethod, &r.ciObs); err != nil {
			return nil, err
		}
		all = append(all, r)
	}
	return all, rows.Err()
}

func insertQueueItems013(ctx context.Context, tx *sql.Tx, all []queueItemRow013, gen *v7Mapper, maps *migration013Maps) error {
	for _, r := range all {
		newID, err := gen.next(r.enqAt)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO queue_items_v7 (
				id, repo_full_name, pr_number, base_branch, head_branch, head_sha, base_sha, bot_updated_sha,
				title, author, html_url, state, priority_weight, priority_label, depends_on_json,
				author_push_count, conflict_check_count, last_error, last_ci_summary, last_ci_url,
				enqueued_at, state_entered_at, updated_at, promoted_at, ci_started_at, completed_at,
				branch_update_count, eject_category, merged_by_queue, batch_id, force_serial,
				merge_attempt_method, ci_observation_json
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, r.repo, r.prNum, r.baseBranch, r.headBranch, r.headSHA, r.baseSHA, r.botSHA,
			r.title, r.author, r.htmlURL, r.state, r.prioWeight, r.prioLabel, r.depsJSON,
			r.pushCnt, r.conflictCnt, r.lastErr, r.lastCISum, r.lastCIURL,
			r.enqAt, r.stateAt, r.updAt, r.promAt, r.ciStartAt, r.compAt,
			r.updateCnt, r.ejectCat, r.mergedQ, mapOptionalIntFK(r.oldBatchID, maps.batches), r.forceSerial,
			r.mergeMethod, r.ciObs); err != nil {
			return err
		}
	}
	return nil
}

func rebuildAuditEvents013(ctx context.Context, tx *sql.Tx, gen *v7Mapper) error {
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE audit_events_v7 (
			`+uuidPKCol+`,
			repo_full_name TEXT NOT NULL,
			pr_number INTEGER NOT NULL DEFAULT 0,
			kind TEXT NOT NULL,
			from_state TEXT NOT NULL DEFAULT '',
			to_state TEXT NOT NULL DEFAULT '',
			head_sha TEXT NOT NULL DEFAULT '',
			message TEXT NOT NULL,
			details_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL,
			actor TEXT NOT NULL DEFAULT ''
		)`); err != nil {
		return err
	}

	type row struct {
		oldID                                                             int64
		prNum                                                             int
		repo, kind, fromState, toState, headSHA, msg, details, crt, actor string
	}
	var all []row
	if err := func() error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, repo_full_name, pr_number, kind, from_state, to_state, head_sha, message, details_json, created_at, actor
			FROM audit_events ORDER BY id ASC`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.oldID, &r.repo, &r.prNum, &r.kind, &r.fromState, &r.toState, &r.headSHA, &r.msg, &r.details, &r.crt, &r.actor); err != nil {
				return err
			}
			all = append(all, r)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	for _, r := range all {
		newID, err := gen.next(r.crt)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO audit_events_v7 (
				id, repo_full_name, pr_number, kind, from_state, to_state, head_sha, message, details_json, created_at, actor
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, r.repo, r.prNum, r.kind, r.fromState, r.toState, r.headSHA, r.msg, r.details, r.crt, r.actor); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE audit_events`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE audit_events_v7 RENAME TO audit_events`); err != nil {
		return err
	}
	for _, ddl := range []string{
		`CREATE INDEX IF NOT EXISTS idx_audit_events_created_at ON audit_events(created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_created_id ON audit_events(created_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_repo_pr ON audit_events(repo_full_name, pr_number)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_kind_created ON audit_events(kind, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_repo_nocase_id ON audit_events(repo_full_name COLLATE NOCASE, pr_number, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_kind_id ON audit_events(kind, id DESC)`,
	} {
		if _, err := tx.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}
	return nil
}

func rebuildSecurityAuditLogs013(ctx context.Context, tx *sql.Tx, gen *v7Mapper, maps *migration013Maps) error {
	if _, err := tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS trg_sec_audit_no_update`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE security_audit_logs_v7 (
			`+uuidPKCol+`,
			category TEXT NOT NULL,
			action TEXT NOT NULL,
			result TEXT NOT NULL DEFAULT 'success',
			actor_type TEXT NOT NULL DEFAULT 'system',
			actor_id TEXT NOT NULL DEFAULT '',
			actor_name TEXT NOT NULL DEFAULT '',
			target_type TEXT NOT NULL DEFAULT '',
			target_id TEXT NOT NULL DEFAULT '',
			ip_address TEXT NOT NULL DEFAULT '',
			request_id TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			metadata_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL
		)`); err != nil {
		return err
	}

	type row struct {
		oldID                                                                         int64
		cat, act, res, actorType, actorID, actorName, targetType, targetID, ip, reqID string
		summary, meta, crt                                                            string
	}
	var all []row
	if err := func() error {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, category, action, result, actor_type, actor_id, actor_name,
			       target_type, target_id, ip_address, request_id, summary, metadata_json, created_at
			FROM security_audit_logs ORDER BY id ASC`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.oldID, &r.cat, &r.act, &r.res, &r.actorType, &r.actorID, &r.actorName,
				&r.targetType, &r.targetID, &r.ip, &r.reqID, &r.summary, &r.meta, &r.crt); err != nil {
				return err
			}
			all = append(all, r)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	for _, r := range all {
		newID, err := gen.next(r.crt)
		if err != nil {
			return err
		}
		mappedActorID := remapNumericID(r.actorID, maps.users)
		mappedTargetID := remapSecurityTargetID(r.targetType, r.targetID, maps)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO security_audit_logs_v7 (
				id, category, action, result, actor_type, actor_id, actor_name,
				target_type, target_id, ip_address, request_id, summary, metadata_json, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, r.cat, r.act, r.res, r.actorType, mappedActorID, r.actorName,
			r.targetType, mappedTargetID, r.ip, r.reqID, r.summary, r.meta, r.crt); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE security_audit_logs`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE security_audit_logs_v7 RENAME TO security_audit_logs`); err != nil {
		return err
	}
	for _, ddl := range []string{
		`CREATE INDEX IF NOT EXISTS idx_sec_audit_created_id ON security_audit_logs(created_at DESC, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_sec_audit_category_id ON security_audit_logs(category, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_sec_audit_action_id ON security_audit_logs(action, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_sec_audit_actor_nocase_id ON security_audit_logs(actor_name COLLATE NOCASE, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_sec_audit_target_id ON security_audit_logs(target_type, target_id, id DESC)`,
		`CREATE TRIGGER IF NOT EXISTS trg_sec_audit_no_update BEFORE UPDATE ON security_audit_logs BEGIN SELECT RAISE(ABORT, 'security_audit_logs is append-only'); END`,
	} {
		if _, err := tx.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}
	return nil
}
