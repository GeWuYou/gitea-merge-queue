package handler

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/realtime"
	"github.com/GeWuYou/mergerail/internal/scheduler"
)

func (s *Server) ListRepos(ctx context.Context, _ generated.ListReposRequestObject) (generated.ListReposResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapReposRead); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)
	diags, err := s.engine.RepoDiagnostics(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]generated.RepoDiagnostic, 0, len(diags))
	for _, d := range diags {
		out = append(out, s.toRepoDiagnosticDTO(d))
	}
	return generated.ListRepos200JSONResponse{Repos: out}, nil
}

func (s *Server) ListAvailableRepos(ctx context.Context, request generated.ListAvailableReposRequestObject) (generated.ListAvailableReposResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapReposRead)
	if err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)

	botLogin := ""
	if u, ok := s.engine.BotUser(); ok {
		botLogin = u.Login
	} else if u, pErr := s.engine.ProbeForge(ctx); pErr == nil {
		botLogin = u.Login
	}

	botRepos, err := s.engine.ForgeClient().ListAccessibleRepos(ctx)
	if err != nil {
		return nil, err
	}

	type mergedEntry struct {
		repo          forge.Repository
		botAccessible bool
	}
	merged := make(map[string]mergedEntry, len(botRepos))
	for _, r := range botRepos {
		key := strings.ToLower(strings.TrimSpace(r.FullName))
		if key == "" {
			continue
		}
		merged[key] = mergedEntry{repo: r, botAccessible: true}
	}

	oauthAvailable := false
	if s.authSvc != nil && actor.UserID != "" {
		if userToken, ok, tErr := s.authSvc.GetUserForgeAccessToken(ctx, actor.UserID); tErr == nil && ok && userToken != "" {
			if userRepos, uErr := s.engine.ForgeClient().ListUserReposWithToken(ctx, userToken); uErr == nil {
				oauthAvailable = true
				for _, r := range userRepos {
					key := strings.ToLower(strings.TrimSpace(r.FullName))
					if key == "" {
						continue
					}
					if existing, exists := merged[key]; exists {
						if existing.repo.Description == "" {
							existing.repo.Description = r.Description
						}
						merged[key] = existing
					} else {
						merged[key] = mergedEntry{repo: r, botAccessible: false}
					}
				}
			}
		}
	}

	query := ""
	if request.Params.Q != nil {
		query = strings.ToLower(strings.TrimSpace(*request.Params.Q))
	}

	gp := s.policy.Global()
	out := make([]generated.AvailableRepo, 0, len(merged))
	for _, entry := range merged {
		r := entry.repo
		if query != "" {
			if !strings.Contains(strings.ToLower(r.FullName), query) &&
				!strings.Contains(strings.ToLower(r.Description), query) {
				continue
			}
		}
		owner, repoName := splitRepoPair(r.FullName)
		defBranch := r.DefaultBranch
		if defBranch == "" {
			defBranch = "main"
		}
		managed := gp.IsRepoAllowed(r.FullName)
		eff := s.policy.EffectiveLocal(owner, repoName, defBranch)
		var enrollMode *generated.EnrollmentMode
		if em := eff.EffectiveEnrollmentMode(); em != "" {
			v := generated.EnrollmentMode(em)
			enrollMode = &v
		}
		var hasBP *bool
		var batchCompat *bool
		if entry.botAccessible && managed && owner != "" && repoName != "" {
			if diag, dErr := s.engine.InspectRepoDiagnostic(ctx, owner, repoName); dErr == nil {
				hasBP = boolPtr(diag.HasBranchProtection)
				batchCompat = boolPtr(diag.BatchCompatible)
			}
		}
		out = append(out, generated.AvailableRepo{
			FullName:            r.FullName,
			DefaultBranch:       defBranch,
			DefaultMergeStyle:   strPtrOrNil(r.DefaultMergeStyle),
			Description:         strPtrOrNil(r.Description),
			Private:             r.Private,
			Archived:            r.Archived,
			Mirror:              r.Mirror,
			HTMLURL:             strPtrOrNil(s.rewritePublicURL(r.HTMLURL)),
			BotAccessible:       entry.botAccessible,
			Managed:             managed,
			PoolName:            strPtrOrNil(eff.PoolName),
			EnrollmentMode:      enrollMode,
			HasBranchProtection: hasBP,
			BatchCompatible:     batchCompat,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Managed != out[j].Managed {
			return out[i].Managed
		}
		if out[i].BotAccessible != out[j].BotAccessible {
			return out[i].BotAccessible
		}
		return strings.ToLower(out[i].FullName) < strings.ToLower(out[j].FullName)
	})

	return generated.ListAvailableRepos200JSONResponse{
		BotLogin:            botLogin,
		OauthTokenAvailable: oauthAvailable,
		Repos:               out,
	}, nil
}

func (s *Server) LinkRepo(ctx context.Context, request generated.LinkRepoRequestObject) (generated.LinkRepoResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapReposWrite)
	if err != nil {
		return nil, err
	}
	if _, err := s.authorize(ctx, auth.CapPoliciesWrite); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)

	owner := strings.TrimSpace(request.Owner)
	repoName := strings.TrimSpace(request.Repo)
	if owner == "" || repoName == "" || strings.ContainsAny(owner+repoName, " \t\r\n") {
		return nil, fmt.Errorf("%w: invalid owner/repo", domain.ErrInvalidPolicy)
	}
	fullName := owner + "/" + repoName

	grantBot := true
	botPerm := "admin"
	syncLabels := false
	enableBatch := false
	var poolName string
	var enrollMode *string
	var dryRun *bool

	if request.Body != nil {
		if request.Body.GrantBotCollaborator != nil {
			grantBot = *request.Body.GrantBotCollaborator
		}
		if request.Body.BotPermission != nil && strings.TrimSpace(string(*request.Body.BotPermission)) != "" {
			botPerm = strings.TrimSpace(string(*request.Body.BotPermission))
			if botPerm != "write" && botPerm != "admin" {
				return nil, fmt.Errorf("%w: bot_permission must be write or admin", domain.ErrInvalidPolicy)
			}
		}
		if request.Body.SyncLabels != nil {
			syncLabels = *request.Body.SyncLabels
		}
		if request.Body.EnableBatchPrerequisites != nil {
			enableBatch = *request.Body.EnableBatchPrerequisites
		}
		if request.Body.PoolName != nil {
			poolName = strings.TrimSpace(*request.Body.PoolName)
		}
		if request.Body.EnrollmentMode != nil {
			v := strings.TrimSpace(string(*request.Body.EnrollmentMode))
			if v != "" && v != "label" && v != "auto_ready" {
				return nil, fmt.Errorf("%w: enrollment_mode must be empty, label, or auto_ready", domain.ErrInvalidPolicy)
			}
			enrollMode = &v
		}
		if request.Body.DryRun != nil {
			dryRun = request.Body.DryRun
		}
	}

	botLogin := ""
	if u, ok := s.engine.BotUser(); ok {
		botLogin = u.Login
	} else if u, pErr := s.engine.ProbeForge(ctx); pErr == nil {
		botLogin = u.Login
	}

	warnings := make([]string, 0)
	botGranted := false
	botCanAccess := false

	if _, getErr := s.engine.ForgeClient().GetRepo(ctx, owner, repoName); getErr == nil {
		botCanAccess = true
	} else if grantBot && botLogin != "" {
		if s.authSvc != nil && actor.UserID != "" {
			if userToken, ok, _ := s.authSvc.GetUserForgeAccessToken(ctx, actor.UserID); ok && userToken != "" {
				if addErr := s.engine.ForgeClient().AddCollaboratorWithToken(ctx, userToken, owner, repoName, botLogin, botPerm); addErr != nil {
					warnings = append(warnings, fmt.Sprintf("Failed to grant %s collaborator access (%s) via OAuth: %v", botLogin, botPerm, addErr))
				} else {
					botGranted = true
					if _, reErr := s.engine.ForgeClient().GetRepo(ctx, owner, repoName); reErr == nil {
						botCanAccess = true
					}
				}
			} else {
				warnings = append(warnings, fmt.Sprintf("Bot %q cannot access %s yet and no Gitea OAuth2 repository token is cached for your account; add %q as a collaborator in Gitea or sign in again via Gitea OAuth2.", botLogin, fullName, botLogin))
			}
		} else {
			warnings = append(warnings, fmt.Sprintf("Bot %q cannot access %s yet; add %q as a collaborator in Gitea.", botLogin, fullName, botLogin))
		}
	} else {
		warnings = append(warnings, fmt.Sprintf("Bot %q cannot currently access %s: %v", botLogin, fullName, getErr))
	}

	// Atomically update global allowlist / denylist with CAS retry.
	if err := s.updateGlobalPolicyWithRetry(ctx, func(gp *domain.GlobalPolicy) bool {
		changed := false
		filteredDeny := make([]string, 0, len(gp.RepoDenylist))
		for _, p := range gp.RepoDenylist {
			if strings.EqualFold(strings.TrimSpace(p), fullName) {
				changed = true
				continue
			}
			filteredDeny = append(filteredDeny, p)
		}
		gp.RepoDenylist = filteredDeny
		if !gp.IsRepoAllowed(fullName) {
			gp.RepoAllowlist = append(gp.RepoAllowlist, fullName)
			changed = true
		}
		return changed
	}); err != nil {
		return nil, err
	}

	// Optional runner pool attachment.
	if poolName != "" {
		pools := s.policy.Pools()
		var targetPool *domain.RunnerPool
		for i := range pools {
			if strings.EqualFold(pools[i].Name, poolName) {
				cp := pools[i]
				targetPool = &cp
				break
			}
		}
		if targetPool == nil {
			warnings = append(warnings, fmt.Sprintf("Runner pool %q does not exist; skipped pool attachment.", poolName))
		} else if !poolMatchesRepo(targetPool.RepoPatterns, fullName) {
			targetPool.RepoPatterns = append(targetPool.RepoPatterns, fullName)
			if _, pErr := s.policy.UpsertPool(ctx, *targetPool); pErr != nil {
				warnings = append(warnings, fmt.Sprintf("Failed to attach %s to pool %q: %v", fullName, poolName, pErr))
			}
		}
	}

	// Optional per-repo override (enrollment_mode / dry_run).
	if enrollMode != nil || dryRun != nil {
		ov := domain.RepoOverride{RepoFullName: fullName}
		if existing, gErr := s.store.GetRepoOverride(ctx, fullName); gErr == nil && existing != nil {
			ov = *existing
		}
		if enrollMode != nil {
			ov.EnrollmentMode = *enrollMode
		}
		if dryRun != nil {
			ov.DryRun = dryRun
		}
		if _, oErr := s.policy.UpsertRepoOverride(ctx, ov); oErr != nil {
			warnings = append(warnings, fmt.Sprintf("Failed to save repository override: %v", oErr))
		}
	}

	labelsCreated := make([]string, 0)
	batchEnabled := false
	var repoDTO *generated.RepoDiagnostic

	if botCanAccess {
		if syncLabels {
			created, _, lErr := s.engine.SyncRepoLabels(ctx, owner, repoName)
			if lErr != nil {
				warnings = append(warnings, fmt.Sprintf("Label sync failed: %v", lErr))
			} else if len(created) > 0 {
				labelsCreated = created
			}
		}
		if enableBatch {
			if _, bErr := s.engine.EnableBatchPrerequisites(ctx, owner, repoName); bErr != nil {
				warnings = append(warnings, fmt.Sprintf("Enable batch prerequisites failed: %v", bErr))
			} else {
				batchEnabled = true
			}
		}
		if diag, dErr := s.engine.InspectRepoDiagnostic(ctx, owner, repoName); dErr == nil {
			dto := s.toRepoDiagnosticDTO(diag)
			repoDTO = &dto
		}
		s.engine.NotifyRepo(owner, repoName)
	} else {
		if syncLabels {
			warnings = append(warnings, "Skipped label sync because bot cannot access repository yet.")
		}
		if enableBatch {
			warnings = append(warnings, "Skipped batch prerequisites because bot cannot access repository yet.")
		}
	}

	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryRepo,
		Action:       domain.AuditActionRepoLinked,
		TargetType:   "repo",
		TargetID:     fullName,
		Summary:      fmt.Sprintf("Linked repository %s to merge queue (bot_granted=%v, labels_created=%d, batch_prereqs=%v)", fullName, botGranted, len(labelsCreated), batchEnabled),
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{"repo": fullName, "bot_granted": botGranted, "labels_created": labelsCreated, "batch_prereqs": batchEnabled, "pool": poolName}),
	})

	return generated.LinkRepo200JSONResponse{
		Ok:                        true,
		RepoFullName:              fullName,
		Managed:                   s.policy.Global().IsRepoAllowed(fullName),
		BotCollaboratorGranted:    botGranted,
		LabelsCreated:             labelsCreated,
		BatchPrerequisitesEnabled: batchEnabled,
		Warnings:                  warnings,
		Repo:                      repoDTO,
	}, nil
}

func (s *Server) UnlinkRepo(ctx context.Context, request generated.UnlinkRepoRequestObject) (generated.UnlinkRepoResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapReposWrite)
	if err != nil {
		return nil, err
	}
	if _, err := s.authorize(ctx, auth.CapPoliciesWrite); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)

	owner := strings.TrimSpace(request.Owner)
	repoName := strings.TrimSpace(request.Repo)
	if owner == "" || repoName == "" {
		return nil, fmt.Errorf("%w: invalid owner/repo", domain.ErrInvalidPolicy)
	}
	fullName := owner + "/" + repoName

	if err := s.updateGlobalPolicyWithRetry(ctx, func(gp *domain.GlobalPolicy) bool {
		changed := false
		hadAllowlist := len(gp.RepoAllowlist) > 0
		filteredAllow := make([]string, 0, len(gp.RepoAllowlist))
		for _, p := range gp.RepoAllowlist {
			if strings.EqualFold(strings.TrimSpace(p), fullName) {
				continue
			}
			filteredAllow = append(filteredAllow, p)
		}
		// Never empty a non-empty allowlist (empty allowlist means allow-all in IsRepoAllowed).
		if hadAllowlist && len(filteredAllow) > 0 && len(filteredAllow) < len(gp.RepoAllowlist) {
			gp.RepoAllowlist = filteredAllow
			changed = true
		}
		if gp.IsRepoAllowed(fullName) {
			alreadyDenied := false
			for _, p := range gp.RepoDenylist {
				if strings.EqualFold(strings.TrimSpace(p), fullName) {
					alreadyDenied = true
					break
				}
			}
			if !alreadyDenied {
				gp.RepoDenylist = append(gp.RepoDenylist, fullName)
				changed = true
			}
		}
		return changed
	}); err != nil {
		return nil, err
	}

	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:     domain.AuditCategoryRepo,
		Action:       domain.AuditActionRepoUnlinked,
		TargetType:   "repo",
		TargetID:     fullName,
		Summary:      fmt.Sprintf("Unlinked repository %s from merge queue", fullName),
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{"repo": fullName}),
	})

	return generated.UnlinkRepo200JSONResponse{
		Ok:      true,
		Message: fmt.Sprintf("repository %s unlinked from merge queue", fullName),
	}, nil
}

func (s *Server) SyncRepoLabels(ctx context.Context, request generated.SyncRepoLabelsRequestObject) (generated.SyncRepoLabelsResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapReposWrite); err != nil {
		return nil, err
	}
	created, existing, err := s.engine.SyncRepoLabels(requestContext(ctx), request.Owner, request.Repo)
	if err != nil {
		return nil, err
	}
	if s.realtime != nil {
		s.realtime.Publish(realtime.TopicRepos)
	}
	return generated.SyncRepoLabels200JSONResponse{
		Created:  created,
		Existing: existing,
	}, nil
}

func (s *Server) EnableRepoBatchPrerequisites(ctx context.Context, request generated.EnableRepoBatchPrerequisitesRequestObject) (generated.EnableRepoBatchPrerequisitesResponseObject, error) {
	if _, err := s.authorize(ctx, auth.CapReposWrite); err != nil {
		return nil, err
	}
	if _, err := s.engine.EnableBatchPrerequisites(requestContext(ctx), request.Owner, request.Repo); err != nil {
		return nil, err
	}
	if s.realtime != nil {
		s.realtime.Publish(realtime.TopicRepos)
	}
	return generated.EnableRepoBatchPrerequisites200JSONResponse{
		Ok:      true,
		Message: "batch prerequisites enabled (fast-forward-only, manual merge, autodetect manual merge)",
	}, nil
}

func (s *Server) toRepoDiagnosticDTO(d scheduler.RepoDiagnostic) generated.RepoDiagnostic {
	ctxs := d.StatusCheckContexts
	if ctxs == nil {
		ctxs = []string{}
	}
	var enrollMode *generated.EnrollmentMode
	if d.EnrollmentMode != "" {
		em := generated.EnrollmentMode(d.EnrollmentMode)
		enrollMode = &em
	}
	return generated.RepoDiagnostic{
		FullName:                   d.FullName,
		DefaultBranch:              d.DefaultBranch,
		DefaultMergeStyle:          d.DefaultMergeStyle,
		Managed:                    d.Managed,
		Paused:                     d.Paused,
		DryRun:                     d.DryRun,
		PoolName:                   d.PoolName,
		EnrollmentMode:             enrollMode,
		HasBranchProtection:        d.HasBranchProtection,
		StatusCheckEnabled:         d.StatusCheckEnabled,
		BlockOnOutdatedBranch:      d.BlockOnOutdatedBranch,
		BlockAdminMergeOverride:    d.BlockAdminMergeOverride,
		RequiredApprovals:          intPtr(d.RequiredApprovals),
		AllowFastForwardOnlyMerge:  boolPtr(d.AllowFastForwardOnlyMerge),
		AllowManualMerge:           boolPtr(d.AllowManualMerge),
		AutodetectManualMerge:      boolPtr(d.AutodetectManualMerge),
		BatchCompatible:            boolPtr(d.BatchCompatible),
		BatchIncompatibilityReason: strPtrOrNil(d.BatchIncompatibility),
		StatusCheckContexts:        ctxs,
		HTMLURL:                    strPtrOrNil(s.rewritePublicURL(d.HTMLURL)),
	}
}

func poolMatchesRepo(patterns []string, fullName string) bool {
	for _, p := range patterns {
		if domain.MatchRepoPattern(p, fullName) {
			return true
		}
	}
	return false
}

func (s *Server) updateGlobalPolicyWithRetry(ctx context.Context, mutate func(gp *domain.GlobalPolicy) bool) error {
	for attempt := range 3 {
		gp := s.policy.Global()
		if !mutate(&gp) {
			return nil
		}
		_, err := s.policy.UpdateGlobal(ctx, gp)
		if err == nil {
			return nil
		}
		if isErr(err, domain.ErrVersionConflict) && attempt < 2 {
			continue
		}
		return err
	}
	return domain.ErrVersionConflict
}
