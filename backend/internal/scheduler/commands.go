package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/auth"
	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

// PRCommentCommandEvent describes an inbound pull request comment event to evaluate for slash commands.
type PRCommentCommandEvent struct {
	Owner     string
	Repo      string
	PRNumber  int
	CommentID int64
	Author    string
	Body      string
}

// ParsePRCommand inspects the first non-empty trimmed line of body for a `/mergerail <subcommand>` directive.
// Returns the lowercased subcommand and true when matched, or ("", false) for normal comments.
func ParsePRCommand(body string) (string, bool) {
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "/mergerail") {
			return "", false
		}
		return strings.ToLower(strings.TrimSpace(fields[1])), true
	}
	return "", false
}

// HandlePRCommentCommand evaluates and executes `/mergerail <subcommand>` PR slash commands.
func (e *Engine) HandlePRCommentCommand(ctx context.Context, ev PRCommentCommandEvent) {
	owner := strings.TrimSpace(ev.Owner)
	repo := strings.TrimSpace(ev.Repo)
	if owner == "" || repo == "" || ev.PRNumber <= 0 {
		return
	}
	author := strings.TrimSpace(ev.Author)
	if e.isBotLogin(ctx, author) {
		return
	}
	subcmd, ok := ParsePRCommand(ev.Body)
	if !ok {
		return
	}
	fullName := owner + "/" + repo
	if !e.policy.Global().IsRepoAllowed(fullName) {
		return
	}
	eff := e.effectivePolicyForCommand(ctx, owner, repo)
	if !eff.PRCommandsEnabled {
		return
	}

	switch subcmd {
	case "status":
		e.handleStatusCommand(ctx, owner, repo, eff, ev)
	case "retry", "promote", "hold", "unhold", "dequeue":
		e.handleWriteCommand(ctx, owner, repo, eff, ev, subcmd)
	default:
		e.bestEffortReact(ctx, owner, repo, ev.CommentID, "confused")
		msg := fmt.Sprintf("Unknown MergeRail command `%s`.\n\nSupported commands: `/mergerail status`, `/mergerail retry`, `/mergerail promote`, `/mergerail hold`, `/mergerail unhold`, `/mergerail dequeue`.", subcmd)
		e.bestEffortComment(ctx, owner, repo, ev.PRNumber, msg)
	}
}

func (e *Engine) isBotLogin(ctx context.Context, username string) bool {
	if username == "" {
		return false
	}
	u, ready := e.BotUser()
	if !ready {
		if probed, err := e.ProbeForge(ctx); err == nil {
			u = probed
			ready = true
		}
	}
	return ready && u.Login != "" && strings.EqualFold(u.Login, username)
}

func (e *Engine) effectivePolicyForCommand(ctx context.Context, owner, repo string) domain.EffectivePolicy {
	fullName := owner + "/" + repo
	defaultBranch := ""
	if known, err := e.store.ListKnownRepos(ctx); err == nil {
		for _, kr := range known {
			if strings.EqualFold(kr.FullName, fullName) {
				defaultBranch = kr.DefaultBranch
				break
			}
		}
	}
	if defaultBranch == "" {
		if info, err := e.forge.GetRepo(ctx, owner, repo); err == nil {
			defaultBranch = info.DefaultBranch
		}
	}
	if defaultBranch == "" {
		defaultBranch = "main"
	}
	return e.policy.Effective(ctx, owner, repo, defaultBranch)
}

func (e *Engine) handleStatusCommand(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	ev PRCommentCommandEvent,
) {
	if cmdSupport, ok := e.forge.(forge.CommentCommandSupport); ok {
		author := strings.TrimSpace(ev.Author)
		if author == "" {
			return
		}
		perm, err := cmdSupport.GetCollaboratorPermission(ctx, owner, repo, author)
		if err != nil {
			e.logger.Warn("check collaborator permission for status command failed",
				"repo", owner+"/"+repo, "pr", ev.PRNumber, "author", author, "error", err)
			e.bestEffortReact(ctx, owner, repo, ev.CommentID, "-1")
			e.bestEffortComment(ctx, owner, repo, ev.PRNumber,
				fmt.Sprintf("@%s could not verify repository read permission to query MergeRail status.", author))
			return
		}
		normPerm := strings.ToLower(strings.TrimSpace(perm))
		if normPerm == "" || normPerm == "none" {
			e.bestEffortReact(ctx, owner, repo, ev.CommentID, "-1")
			e.bestEffortComment(ctx, owner, repo, ev.PRNumber,
				fmt.Sprintf("@%s repository read permission is required to query MergeRail status.", author))
			return
		}
	}
	body := e.buildPRStatusReply(ctx, owner, repo, eff, ev.PRNumber)
	e.bestEffortReact(ctx, owner, repo, ev.CommentID, "eyes")
	e.bestEffortComment(ctx, owner, repo, ev.PRNumber, body)
}

func (e *Engine) buildPRStatusReply(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	prNumber int,
) string {
	fullName := owner + "/" + repo
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "**MergeRail Status for PR #%d**\n\n", prNumber)

	item, err := e.store.GetOpenQueueItem(ctx, fullName, prNumber)
	switch {
	case err != nil:
		_, _ = fmt.Fprintf(&b, "- **Queue State**: unavailable (%v)\n", err)
	case item == nil:
		e.writeUnqueuedPRStatus(ctx, &b, owner, repo, eff, prNumber)
	default:
		e.writeQueuedPRStatus(ctx, &b, fullName, *item)
	}
	b.WriteString("\nCommands: `/mergerail status` | `/mergerail retry` | `/mergerail promote` | `/mergerail hold` | `/mergerail unhold` | `/mergerail dequeue`")
	return b.String()
}

func (e *Engine) writeUnqueuedPRStatus(
	ctx context.Context,
	b *strings.Builder,
	owner, repo string,
	eff domain.EffectivePolicy,
	prNumber int,
) {
	b.WriteString("- **Queue State**: Not currently queued")
	pr, prErr := e.forge.GetPull(ctx, owner, repo, prNumber)
	if prErr != nil {
		b.WriteString("\n")
		return
	}
	if holdLbl, held := eff.HasHoldLabel(pr.LabelNames()); held {
		_, _ = fmt.Fprintf(b, " (held by label `%s`)", holdLbl)
	} else if eff.Labels.Failed != "" && pr.HasLabel(eff.Labels.Failed) {
		_, _ = fmt.Fprintf(b, " (has failed label `%s`)", eff.Labels.Failed)
	}
	b.WriteString("\n")
}

func (e *Engine) writeQueuedPRStatus(ctx context.Context, b *strings.Builder, fullName string, item domain.QueueItem) {
	_, _ = fmt.Fprintf(b, "- **Queue State**: `%s` (priority `%d`)\n", item.State, item.PriorityWeight)
	if pos, total := e.queuePosition(ctx, fullName, item); pos > 0 {
		_, _ = fmt.Fprintf(b, "- **Queue Position**: %d of %d on `%s`\n", pos, total, item.BaseBranch)
	}
	if item.BatchID != "" {
		_, _ = fmt.Fprintf(b, "- **Batch**: `%s`\n", domain.FormatCandidateRef(item.BatchID))
	}
	if item.LastCISummary != "" {
		_, _ = fmt.Fprintf(b, "- **CI**: %s", item.LastCISummary)
		if pubURL := e.publicForgeURL(item.LastCIURL); pubURL != "" {
			_, _ = fmt.Fprintf(b, " (%s)", pubURL)
		}
		b.WriteString("\n")
	}
	if item.LastError != "" {
		_, _ = fmt.Fprintf(b, "- **Last Error**: %s\n", item.LastError)
	}
	e.writeFailedJobsStatus(b, e.collectCommandStatusFailedJobs(ctx, fullName, item))
}

func (e *Engine) writeFailedJobsStatus(b *strings.Builder, failedJobs []domain.FailedJobSummary) {
	if len(failedJobs) == 0 {
		return
	}
	b.WriteString("- **Recent Failed Jobs**:\n")
	for _, job := range failedJobs {
		name := strings.ReplaceAll(strings.TrimSpace(job.Name), "`", "'")
		if name == "" {
			name = fmt.Sprintf("job-%d", job.ID)
		}
		if pubURL := e.publicForgeURL(job.URL); pubURL != "" {
			_, _ = fmt.Fprintf(b, "  - `%s` (%s) — %s\n", name, job.Conclusion, pubURL)
		} else {
			_, _ = fmt.Fprintf(b, "  - `%s` (%s)\n", name, job.Conclusion)
		}
	}
}

func (e *Engine) queuePosition(ctx context.Context, fullName string, target domain.QueueItem) (int, int) {
	items, err := e.store.ListOpenQueueItemsByRepo(ctx, fullName)
	if err != nil {
		return 0, 0
	}
	sameBase := make([]domain.QueueItem, 0, len(items))
	for _, it := range items {
		if it.BaseBranch == target.BaseBranch {
			sameBase = append(sameBase, it)
		}
	}
	sort.Slice(sameBase, func(i, j int) bool {
		if sameBase[i].State.IsActive() != sameBase[j].State.IsActive() {
			return sameBase[i].State.IsActive()
		}
		return domain.PriorityLess(sameBase[i], sameBase[j])
	})
	for idx, it := range sameBase {
		if it.PRNumber == target.PRNumber {
			return idx + 1, len(sameBase)
		}
	}
	return 0, len(sameBase)
}

func (e *Engine) collectCommandStatusFailedJobs(ctx context.Context, fullName string, item domain.QueueItem) []domain.FailedJobSummary {
	if len(item.CIObservation.FailedJobs) > 0 {
		return item.CIObservation.FailedJobs
	}
	if item.BatchID != "" {
		if batches, err := e.store.ListActiveBatchesByRepo(ctx, fullName); err == nil {
			for _, batch := range batches {
				if batch.ID == item.BatchID && len(batch.CIObservation.FailedJobs) > 0 {
					return batch.CIObservation.FailedJobs
				}
			}
		}
	}
	return nil
}

func (e *Engine) handleWriteCommand(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	ev PRCommentCommandEvent,
	subcmd string,
) {
	fullName := owner + "/" + repo
	author := strings.TrimSpace(ev.Author)
	perm, allowed, permErr := e.verifyCommandWritePermission(ctx, owner, repo, author)
	if !allowed {
		reason := "insufficient repository permission"
		if permErr != nil {
			reason = permErr.Error()
		}
		e.auditPRCommand(ctx, fullName, ev, subcmd, perm, domain.AuditResultDenied, reason)
		e.bestEffortReact(ctx, owner, repo, ev.CommentID, "-1")
		e.bestEffortComment(ctx, owner, repo, ev.PRNumber,
			fmt.Sprintf("@%s `/mergerail %s` requires `write` or `admin` repository permission.", author, subcmd))
		return
	}

	successMsg, execErr := e.executeWriteSubcommand(ctx, owner, repo, eff, ev.PRNumber, author, subcmd)
	if execErr != nil {
		e.auditPRCommand(ctx, fullName, ev, subcmd, perm, domain.AuditResultFailed, execErr.Error())
		e.bestEffortReact(ctx, owner, repo, ev.CommentID, "confused")
		e.bestEffortComment(ctx, owner, repo, ev.PRNumber,
			fmt.Sprintf("@%s could not execute `/mergerail %s`: %s", author, subcmd, formatCommandError(execErr)))
		return
	}

	e.auditPRCommand(ctx, fullName, ev, subcmd, perm, domain.AuditResultSuccess, "")
	e.bestEffortReact(ctx, owner, repo, ev.CommentID, "+1")
	if successMsg != "" {
		e.bestEffortComment(ctx, owner, repo, ev.PRNumber, successMsg)
	}
}

func (e *Engine) executeWriteSubcommand(
	ctx context.Context,
	owner, repo string,
	_ domain.EffectivePolicy,
	prNumber int,
	author, subcmd string,
) (string, error) {
	actorCtx := auth.WithActor(ctx, &auth.Actor{Username: author, Role: "operator"})
	switch subcmd {
	case "retry":
		return fmt.Sprintf("Re-queued PR #%d for MergeRail reconciliation (requested by @%s).", prNumber, author),
			e.ManualRetry(actorCtx, owner, repo, prNumber)
	case "promote":
		return fmt.Sprintf("Promoted PR #%d to the front of the waiting queue (requested by @%s).", prNumber, author),
			e.ManualPromote(actorCtx, owner, repo, prNumber)
	case "hold":
		return fmt.Sprintf("Placed PR #%d on hold and paused merge queue enrollment (requested by @%s).", prNumber, author),
			e.ManualHold(actorCtx, owner, repo, prNumber)
	case "unhold":
		return fmt.Sprintf("Removed hold labels from PR #%d and resumed merge queue eligibility (requested by @%s).", prNumber, author),
			e.ManualUnhold(actorCtx, owner, repo, prNumber)
	case "dequeue":
		reason := fmt.Sprintf("Dequeued via /mergerail dequeue by @%s", author)
		return fmt.Sprintf("Dequeued PR #%d from the merge queue (requested by @%s).", prNumber, author),
			e.ManualDequeue(actorCtx, owner, repo, prNumber, reason)
	default:
		return "", fmt.Errorf("unsupported command %q", subcmd)
	}
}

func (e *Engine) auditPRCommand(
	ctx context.Context,
	fullName string,
	ev PRCommentCommandEvent,
	subcmd, perm string,
	result domain.SecurityAuditResult,
	detail string,
) {
	author := strings.TrimSpace(ev.Author)
	prStr := strconv.Itoa(ev.PRNumber)
	meta := map[string]any{
		"repo": fullName, "pr_number": ev.PRNumber, "command": subcmd,
		"permission": perm, "comment_id": ev.CommentID,
	}
	var summary, summaryKey string
	params := map[string]string{"actor": author, "command": subcmd, "repo": fullName, "pr": prStr}
	switch result {
	case domain.AuditResultDenied:
		summary = fmt.Sprintf("Denied PR command /mergerail %s on %s #%d by %s (permission=%s)", subcmd, fullName, ev.PRNumber, author, perm)
		summaryKey = "audit_summary.pr_command_denied"
		params["permission"] = perm
		meta["reason"] = detail
	case domain.AuditResultFailed:
		summary = fmt.Sprintf("PR command /mergerail %s on %s #%d by %s failed: %s", subcmd, fullName, ev.PRNumber, author, detail)
		summaryKey = "audit_summary.pr_command_failed"
		params["error"] = detail
		meta["error"] = detail
	default:
		summary = fmt.Sprintf("Executed PR command /mergerail %s on %s #%d by %s", subcmd, fullName, ev.PRNumber, author)
		summaryKey = "audit_summary.pr_command_executed"
	}
	e.recordCommandSecurityAudit(ctx, domain.SecurityAuditLog{
		Category:      domain.AuditCategoryRepo,
		Action:        domain.AuditActionPRCommand,
		Result:        result,
		ActorType:     domain.AuditActorUser,
		ActorName:     author,
		TargetType:    "pull_request",
		TargetID:      fmt.Sprintf("%s#%d", fullName, ev.PRNumber),
		Summary:       summary,
		SummaryKey:    summaryKey,
		SummaryParams: params,
		MetadataJSON:  auth.MarshalAuditMetadata(meta),
	})
}

func (e *Engine) verifyCommandWritePermission(ctx context.Context, owner, repo, username string) (string, bool, error) {
	if strings.TrimSpace(username) == "" {
		return "none", false, errors.New("comment author is empty")
	}
	cmdSupport, ok := e.forge.(forge.CommentCommandSupport)
	if !ok {
		return "unknown", false, errors.New("forge client does not support collaborator permission checks")
	}
	perm, err := cmdSupport.GetCollaboratorPermission(ctx, owner, repo, username)
	if err != nil {
		return "error", false, err
	}
	norm := strings.ToLower(strings.TrimSpace(perm))
	if norm == "" {
		norm = "none"
	}
	return norm, norm == "write" || norm == "admin", nil
}

// ManualHold and ManualUnhold live in commands_ops.go.

func formatCommandError(err error) string {
	switch {
	case errors.Is(err, domain.ErrAlreadyQueued):
		return "pull request is already in the merge queue."
	case errors.Is(err, domain.ErrPRNotOpen):
		return "pull request is not open."
	case errors.Is(err, domain.ErrNotFound):
		return "pull request is not currently in the merge queue."
	default:
		return err.Error()
	}
}

func (e *Engine) recordCommandSecurityAudit(ctx context.Context, entry domain.SecurityAuditLog) {
	if e.store == nil {
		return
	}
	entry.CreatedAt = e.now()
	if err := e.store.AppendSecurityAudit(ctx, entry); err != nil {
		e.logger.Warn("append PR command security audit failed", "error", err)
	}
}

func (e *Engine) bestEffortReact(ctx context.Context, owner, repo string, commentID int64, reaction string) {
	if commentID <= 0 {
		return
	}
	cmdSupport, ok := e.forge.(forge.CommentCommandSupport)
	if !ok {
		return
	}
	if err := cmdSupport.AddCommentReaction(ctx, owner, repo, commentID, reaction); err != nil {
		e.logger.Debug("best-effort comment reaction failed", "repo", owner+"/"+repo, "comment_id", commentID, "reaction", reaction, "error", err)
	}
}

func (e *Engine) bestEffortComment(ctx context.Context, owner, repo string, prNumber int, body string) {
	if strings.TrimSpace(body) == "" {
		return
	}
	if err := e.forge.CreateIssueComment(ctx, owner, repo, prNumber, body); err != nil {
		e.logger.Warn("post PR command reply comment failed", "repo", owner+"/"+repo, "pr", prNumber, "error", err)
	}
}
