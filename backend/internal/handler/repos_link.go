package handler

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
)

type linkRepoOptions struct {
	grantBot    bool
	botPerm     string
	syncLabels  bool
	enableBatch bool
	poolName    string
	enrollMode  *string
	dryRun      *bool
}

// LinkRepo associates a forge repository with MergeRail and applies optional collaborator, pool, and label setup.
func (s *Server) LinkRepo(ctx context.Context, request generated.LinkRepoRequestObject) (generated.LinkRepoResponseObject, error) {
	owner := strings.TrimSpace(request.Owner)
	repoName := strings.TrimSpace(request.Repo)
	fullName := owner + "/" + repoName
	actor, err := s.authorizeRepo(ctx, auth.CapReposWrite, fullName)
	if err != nil {
		return nil, err
	}
	if _, err := s.authorizeRepo(ctx, auth.CapPoliciesWrite, fullName); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)

	if owner == "" || repoName == "" || strings.ContainsAny(owner+repoName, " \t\r\n") {
		return nil, fmt.Errorf("%w: invalid owner/repo", domain.ErrInvalidPolicy)
	}

	opts, err := parseLinkRepoOptions(request.Body)
	if err != nil {
		return nil, err
	}

	warnings := make([]string, 0)
	botGranted, botCanAccess := s.ensureBotRepoAccess(ctx, actor, owner, repoName, fullName, opts, &warnings)

	if err := s.updateGlobalPolicyWithRetry(ctx, func(gp *domain.GlobalPolicy) bool {
		return allowRepoInGlobalPolicy(gp, fullName)
	}); err != nil {
		return nil, err
	}

	s.attachLinkedRepoPool(ctx, opts.poolName, fullName, &warnings)
	s.upsertLinkedRepoOverride(ctx, fullName, opts, &warnings)
	labelsCreated, batchEnabled, repoDTO := s.applyLinkedRepoSideEffects(ctx, owner, repoName, opts, botCanAccess, &warnings)

	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:   domain.AuditCategoryRepo,
		Action:     domain.AuditActionRepoLinked,
		TargetType: "repo",
		TargetID:   fullName,
		Summary:    fmt.Sprintf("Linked repository %s to merge queue (bot_granted=%v, labels_created=%d, batch_prereqs=%v)", fullName, botGranted, len(labelsCreated), batchEnabled),
		SummaryKey: "audit_summary.repo_linked",
		SummaryParams: map[string]string{
			"repo":          fullName,
			"bot_granted":   strconv.FormatBool(botGranted),
			"labels_count":  strconv.Itoa(len(labelsCreated)),
			"batch_prereqs": strconv.FormatBool(batchEnabled),
		},
		MetadataJSON: auth.MarshalAuditMetadata(map[string]any{"repo": fullName, "bot_granted": botGranted, "labels_created": labelsCreated, "batch_prereqs": batchEnabled, "pool": opts.poolName}),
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

func parseLinkRepoOptions(body *generated.LinkRepoRequest) (linkRepoOptions, error) {
	opts := linkRepoOptions{
		grantBot: true,
		botPerm:  "admin",
	}
	if body == nil {
		return opts, nil
	}
	if body.GrantBotCollaborator != nil {
		opts.grantBot = *body.GrantBotCollaborator
	}
	if body.BotPermission != nil && strings.TrimSpace(string(*body.BotPermission)) != "" {
		opts.botPerm = strings.TrimSpace(string(*body.BotPermission))
		if opts.botPerm != "write" && opts.botPerm != "admin" {
			return opts, fmt.Errorf("%w: bot_permission must be write or admin", domain.ErrInvalidPolicy)
		}
	}
	if body.SyncLabels != nil {
		opts.syncLabels = *body.SyncLabels
	}
	if body.EnableBatchPrerequisites != nil {
		opts.enableBatch = *body.EnableBatchPrerequisites
	}
	if body.PoolName != nil {
		opts.poolName = strings.TrimSpace(*body.PoolName)
	}
	if body.EnrollmentMode != nil {
		v := strings.TrimSpace(string(*body.EnrollmentMode))
		if v != "" && v != "label" && v != "auto_ready" {
			return opts, fmt.Errorf("%w: enrollment_mode must be empty, label, or auto_ready", domain.ErrInvalidPolicy)
		}
		opts.enrollMode = &v
	}
	if body.DryRun != nil {
		opts.dryRun = body.DryRun
	}
	return opts, nil
}

func (s *Server) ensureBotRepoAccess(
	ctx context.Context,
	actor *auth.Actor,
	owner, repoName, fullName string,
	opts linkRepoOptions,
	warnings *[]string,
) (botGranted bool, botCanAccess bool) {
	botLogin := s.resolveBotLogin(ctx)
	_, getErr := s.engine.ForgeClient().GetRepo(ctx, owner, repoName)
	if getErr == nil {
		return false, true
	}
	if !opts.grantBot || botLogin == "" {
		*warnings = append(*warnings, fmt.Sprintf("Bot %q cannot currently access %s: %v", botLogin, fullName, getErr))
		return false, false
	}
	if s.authSvc == nil || actor.UserID == "" {
		*warnings = append(*warnings, fmt.Sprintf("Bot %q cannot access %s yet; add %q as a collaborator in Gitea.", botLogin, fullName, botLogin))
		return false, false
	}
	userToken, ok, _ := s.authSvc.GetUserForgeAccessToken(ctx, actor.UserID)
	if !ok || userToken == "" {
		*warnings = append(*warnings, fmt.Sprintf("Bot %q cannot access %s yet and no Gitea OAuth2 repository token is cached for your account; add %q as a collaborator in Gitea or sign in again via Gitea OAuth2.", botLogin, fullName, botLogin))
		return false, false
	}
	if addErr := s.engine.ForgeClient().AddCollaboratorWithToken(ctx, userToken, owner, repoName, botLogin, opts.botPerm); addErr != nil {
		*warnings = append(*warnings, fmt.Sprintf("Failed to grant %s collaborator access (%s) via OAuth: %v", botLogin, opts.botPerm, addErr))
		return false, false
	}
	_, reErr := s.engine.ForgeClient().GetRepo(ctx, owner, repoName)
	return true, reErr == nil
}

func allowRepoInGlobalPolicy(gp *domain.GlobalPolicy, fullName string) bool {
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
}

func (s *Server) attachLinkedRepoPool(ctx context.Context, poolName, fullName string, warnings *[]string) {
	if poolName == "" {
		return
	}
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
		*warnings = append(*warnings, fmt.Sprintf("Runner pool %q does not exist; skipped pool attachment.", poolName))
		return
	}
	if poolMatchesRepo(targetPool.RepoPatterns, fullName) {
		return
	}
	targetPool.RepoPatterns = append(targetPool.RepoPatterns, fullName)
	if _, err := s.policy.UpsertPool(ctx, *targetPool); err != nil {
		*warnings = append(*warnings, fmt.Sprintf("Failed to attach %s to pool %q: %v", fullName, poolName, err))
	}
}

func (s *Server) upsertLinkedRepoOverride(ctx context.Context, fullName string, opts linkRepoOptions, warnings *[]string) {
	if opts.enrollMode == nil && opts.dryRun == nil {
		return
	}
	ov := domain.RepoOverride{RepoFullName: fullName}
	if existing, err := s.store.GetRepoOverride(ctx, fullName); err == nil && existing != nil {
		ov = *existing
	}
	if opts.enrollMode != nil {
		ov.EnrollmentMode = *opts.enrollMode
	}
	if opts.dryRun != nil {
		ov.DryRun = opts.dryRun
	}
	if _, err := s.policy.UpsertRepoOverride(ctx, ov); err != nil {
		*warnings = append(*warnings, fmt.Sprintf("Failed to save repository override: %v", err))
	}
}

func (s *Server) applyLinkedRepoSideEffects(
	ctx context.Context,
	owner, repoName string,
	opts linkRepoOptions,
	botCanAccess bool,
	warnings *[]string,
) (labelsCreated []string, batchEnabled bool, repoDTO *generated.RepoDiagnostic) {
	labelsCreated = make([]string, 0)
	if !botCanAccess {
		if opts.syncLabels {
			*warnings = append(*warnings, "Skipped label sync because bot cannot access repository yet.")
		}
		if opts.enableBatch {
			*warnings = append(*warnings, "Skipped batch prerequisites because bot cannot access repository yet.")
		}
		return labelsCreated, false, nil
	}
	if opts.syncLabels {
		created, _, err := s.engine.SyncRepoLabels(ctx, owner, repoName)
		if err != nil {
			*warnings = append(*warnings, fmt.Sprintf("Label sync failed: %v", err))
		} else if len(created) > 0 {
			labelsCreated = created
		}
	}
	if opts.enableBatch {
		if _, err := s.engine.EnableBatchPrerequisites(ctx, owner, repoName); err != nil {
			*warnings = append(*warnings, fmt.Sprintf("Enable batch prerequisites failed: %v", err))
		} else {
			batchEnabled = true
		}
	}
	if diag, err := s.engine.InspectRepoDiagnostic(ctx, owner, repoName); err == nil {
		dto := s.toRepoDiagnosticDTO(diag)
		repoDTO = &dto
	}
	s.engine.NotifyRepo(owner, repoName)
	return labelsCreated, batchEnabled, repoDTO
}

// UnlinkRepo disconnects a repository from MergeRail management without deleting historical records.
func (s *Server) UnlinkRepo(ctx context.Context, request generated.UnlinkRepoRequestObject) (generated.UnlinkRepoResponseObject, error) {
	owner := strings.TrimSpace(request.Owner)
	repoName := strings.TrimSpace(request.Repo)
	fullName := owner + "/" + repoName
	actor, err := s.authorizeRepo(ctx, auth.CapReposWrite, fullName)
	if err != nil {
		return nil, err
	}
	if _, err := s.authorizeRepo(ctx, auth.CapPoliciesWrite, fullName); err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)

	if owner == "" || repoName == "" {
		return nil, fmt.Errorf("%w: invalid owner/repo", domain.ErrInvalidPolicy)
	}

	if err := s.updateGlobalPolicyWithRetry(ctx, func(gp *domain.GlobalPolicy) bool {
		return denyRepoInGlobalPolicy(gp, fullName)
	}); err != nil {
		return nil, err
	}
	s.engine.RemoveRepoCache(owner, repoName)

	s.recordSecurityAudit(ctx, actor, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryRepo,
		Action:        domain.AuditActionRepoUnlinked,
		TargetType:    "repo",
		TargetID:      fullName,
		Summary:       fmt.Sprintf("Unlinked repository %s from merge queue", fullName),
		SummaryKey:    "audit_summary.repo_unlinked",
		SummaryParams: map[string]string{"repo": fullName},
		MetadataJSON:  auth.MarshalAuditMetadata(map[string]any{"repo": fullName}),
	})

	return generated.UnlinkRepo200JSONResponse{
		Ok:      true,
		Message: fmt.Sprintf("repository %s unlinked from merge queue", fullName),
	}, nil
}

func denyRepoInGlobalPolicy(gp *domain.GlobalPolicy, fullName string) bool {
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
	if gp.IsRepoAllowed(fullName) && !containsFoldTrimmed(gp.RepoDenylist, fullName) {
		gp.RepoDenylist = append(gp.RepoDenylist, fullName)
		changed = true
	}
	return changed
}

func containsFoldTrimmed(items []string, target string) bool {
	for _, p := range items {
		if strings.EqualFold(strings.TrimSpace(p), target) {
			return true
		}
	}
	return false
}
