package handler

import (
	"context"
	"sort"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
	"github.com/GeWuYou/mergerail/internal/realtime"
	"github.com/GeWuYou/mergerail/internal/scheduler"
)

type availableRepoEntry struct {
	repo          forge.Repository
	botAccessible bool
}

// ListRepos returns diagnostics for all repositories accessible to the merge queue bot.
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

// ListAvailableRepos discovers forge repositories available to link across bot and user OAuth scopes.
func (s *Server) ListAvailableRepos(ctx context.Context, request generated.ListAvailableReposRequestObject) (generated.ListAvailableReposResponseObject, error) {
	actor, err := s.authorize(ctx, auth.CapReposRead)
	if err != nil {
		return nil, err
	}
	ctx = requestContext(ctx)

	botLogin := s.resolveBotLogin(ctx)
	botRepos, err := s.engine.ForgeClient().ListAccessibleRepos(ctx)
	if err != nil {
		return nil, err
	}

	merged := indexBotAccessibleRepos(botRepos)
	oauthAvailable := s.mergeUserOAuthRepos(ctx, actor, merged)

	query := ""
	if request.Params.Q != nil {
		query = strings.ToLower(strings.TrimSpace(*request.Params.Q))
	}

	gp := s.policy.Global()
	out := make([]generated.AvailableRepo, 0, len(merged))
	for _, entry := range merged {
		if !matchesAvailableRepoQuery(entry.repo, query) {
			continue
		}
		out = append(out, s.buildAvailableRepoDTO(ctx, gp, entry))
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

func (s *Server) resolveBotLogin(ctx context.Context) string {
	if u, ok := s.engine.BotUser(); ok {
		return u.Login
	}
	if u, err := s.engine.ProbeForge(ctx); err == nil {
		return u.Login
	}
	return ""
}

func indexBotAccessibleRepos(botRepos []forge.Repository) map[string]availableRepoEntry {
	merged := make(map[string]availableRepoEntry, len(botRepos))
	for _, r := range botRepos {
		key := strings.ToLower(strings.TrimSpace(r.FullName))
		if key == "" {
			continue
		}
		merged[key] = availableRepoEntry{repo: r, botAccessible: true}
	}
	return merged
}

func (s *Server) mergeUserOAuthRepos(ctx context.Context, actor *auth.Actor, merged map[string]availableRepoEntry) bool {
	if s.authSvc == nil || actor.UserID == "" {
		return false
	}
	userToken, ok, err := s.authSvc.GetUserForgeAccessToken(ctx, actor.UserID)
	if err != nil || !ok || userToken == "" {
		return false
	}
	userRepos, err := s.engine.ForgeClient().ListUserReposWithToken(ctx, userToken)
	if err != nil {
		return false
	}
	for _, r := range userRepos {
		key := strings.ToLower(strings.TrimSpace(r.FullName))
		if key == "" {
			continue
		}
		existing, exists := merged[key]
		if !exists {
			merged[key] = availableRepoEntry{repo: r, botAccessible: false}
			continue
		}
		if existing.repo.Description == "" {
			existing.repo.Description = r.Description
			merged[key] = existing
		}
	}
	return true
}

func matchesAvailableRepoQuery(r forge.Repository, query string) bool {
	if query == "" {
		return true
	}
	return strings.Contains(strings.ToLower(r.FullName), query) ||
		strings.Contains(strings.ToLower(r.Description), query)
}

func (s *Server) buildAvailableRepoDTO(ctx context.Context, gp domain.GlobalPolicy, entry availableRepoEntry) generated.AvailableRepo {
	r := entry.repo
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
	var hasBP, batchCompat *bool
	if entry.botAccessible && managed && owner != "" && repoName != "" {
		if diag, err := s.engine.InspectRepoDiagnostic(ctx, owner, repoName); err == nil {
			hasBP = boolPtr(diag.HasBranchProtection)
			batchCompat = boolPtr(diag.BatchCompatible)
		}
	}
	return generated.AvailableRepo{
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
	}
}

// SyncRepoLabels creates any missing standard MergeRail labels in a repository.
func (s *Server) SyncRepoLabels(ctx context.Context, request generated.SyncRepoLabelsRequestObject) (generated.SyncRepoLabelsResponseObject, error) {
	if _, err := s.authorizeRepo(ctx, auth.CapReposWrite, request.Owner+"/"+request.Repo); err != nil {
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

// EnableRepoBatchPrerequisites enables fast-forward-only and manual merge settings required for batching.
func (s *Server) EnableRepoBatchPrerequisites(ctx context.Context, request generated.EnableRepoBatchPrerequisitesRequestObject) (generated.EnableRepoBatchPrerequisitesResponseObject, error) {
	if _, err := s.authorizeRepo(ctx, auth.CapReposWrite, request.Owner+"/"+request.Repo); err != nil {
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
		BatchIncompatibilityCode:   strPtrOrNil(d.BatchIncompatibilityCode),
		BatchIncompatibilityParams: localizedParamsPtr(d.BatchIncompatibilityParams),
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
