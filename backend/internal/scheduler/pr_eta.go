package scheduler

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
)

const (
	etaLookbackWindow = 14 * 24 * time.Hour
	etaCacheTTL       = 60 * time.Second
	maxETASamples     = 50
)

type cachedRepoETA struct {
	byBase    map[string]int
	expiresAt time.Time
}

type repoETACache struct {
	mu      sync.RWMutex
	entries map[string]cachedRepoETA
}

func newRepoETACache() *repoETACache {
	return &repoETACache{entries: make(map[string]cachedRepoETA)}
}

func (e *Engine) ensureETACache() *repoETACache {
	if e.etaCache == nil {
		e.etaCache = newRepoETACache()
	}
	return e.etaCache
}

func (e *Engine) invalidateETACache(repoFullName string) {
	if e == nil || e.etaCache == nil {
		return
	}
	key := strings.ToLower(strings.TrimSpace(repoFullName))
	e.etaCache.mu.Lock()
	delete(e.etaCache.entries, key)
	e.etaCache.mu.Unlock()
}

// repoBranchP50CISec returns the cached rolling median CI duration in seconds for merged
// items on (repoFullName, baseBranch), refreshing at most once per etaCacheTTL per repo.
func (e *Engine) repoBranchP50CISec(ctx context.Context, repoFullName, baseBranch string, now time.Time) int {
	if e == nil || e.store == nil || repoFullName == "" || baseBranch == "" {
		return 0
	}
	repoKey := strings.ToLower(strings.TrimSpace(repoFullName))
	branchKey := strings.ToLower(strings.TrimSpace(baseBranch))
	cache := e.ensureETACache()

	cache.mu.RLock()
	ent, ok := cache.entries[repoKey]
	cache.mu.RUnlock()
	if ok && now.Before(ent.expiresAt) {
		return ent.byBase[branchKey]
	}

	since := now.Add(-etaLookbackWindow)
	completed, err := e.store.ListCompletedItemsSince(ctx, &since, repoFullName)
	if err != nil {
		return 0
	}
	byBase := computeRepoBranchP50s(completed)
	cache.mu.Lock()
	cache.entries[repoKey] = cachedRepoETA{
		byBase:    byBase,
		expiresAt: now.Add(etaCacheTTL),
	}
	cache.mu.Unlock()
	return byBase[branchKey]
}

type completedCISample struct {
	completedAt time.Time
	ciSec       int
}

func computeRepoBranchP50s(completed []domain.QueueItem) map[string]int {
	grouped := make(map[string][]completedCISample)
	for _, it := range completed {
		if it.State != domain.StateMerged {
			continue
		}
		ciSec := it.CITimeSec()
		if ciSec == nil || *ciSec <= 0 {
			continue
		}
		bKey := strings.ToLower(strings.TrimSpace(it.BaseBranch))
		if bKey == "" {
			continue
		}
		grouped[bKey] = append(grouped[bKey], completedCISample{
			completedAt: it.CompletedAt,
			ciSec:       *ciSec,
		})
	}
	out := make(map[string]int, len(grouped))
	for bKey, samples := range grouped {
		sort.Slice(samples, func(i, j int) bool {
			return samples[i].completedAt.After(samples[j].completedAt)
		})
		if len(samples) > maxETASamples {
			samples = samples[:maxETASamples]
		}
		vals := make([]int, len(samples))
		for i, s := range samples {
			vals[i] = s.ciSec
		}
		if med := medianInt(vals); med > 0 {
			out[bKey] = med
		}
	}
	return out
}

func medianInt(values []int) int {
	if len(values) == 0 {
		return 0
	}
	cp := append([]int(nil), values...)
	sort.Ints(cp)
	n := len(cp)
	if n%2 == 1 {
		return cp[n/2]
	}
	return (cp[n/2-1] + cp[n/2]) / 2
}

// estimateQueueETA computes the estimated merge wait from rolling P50 CI duration:
// eta = p50CISec * ceil((aheadCount + 1) / effectiveBatchSize).
func estimateQueueETA(p50CISec, aheadCount, effectiveBatchSize int) (time.Duration, bool) {
	if p50CISec <= 0 {
		return 0, false
	}
	if aheadCount < 0 {
		aheadCount = 0
	}
	if effectiveBatchSize < 1 {
		effectiveBatchSize = 1
	}
	waves := (aheadCount + effectiveBatchSize) / effectiveBatchSize
	if waves < 1 {
		waves = 1
	}
	return time.Duration(p50CISec*waves) * time.Second, true
}

func formatETADuration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	mins := max(int(math.Round(d.Minutes())), 1)
	if mins < 60 {
		return fmt.Sprintf("~%dm", mins)
	}
	hrs := mins / 60
	rem := mins % 60
	if rem == 0 {
		return fmt.Sprintf("~%dh", hrs)
	}
	return fmt.Sprintf("~%dh %dm", hrs, rem)
}

type prQueuePosition struct {
	Position   int
	Total      int
	AheadCount int
}

// computeQueuePositions orders open queue items per base branch (active heads/batches first,
// then QUEUED by priority, then WAITING_DEP by priority) and computes 1-based positions.
func computeQueuePositions(items []domain.QueueItem, batches []domain.QueueBatch) map[int]prQueuePosition {
	batchPosByID := make(map[string]int, len(batches))
	for _, b := range batches {
		batchPosByID[b.ID] = b.TrainPosition
	}
	byBase := make(map[string][]domain.QueueItem)
	for _, it := range items {
		if !it.State.IsOpen() {
			continue
		}
		byBase[it.BaseBranch] = append(byBase[it.BaseBranch], it)
	}
	positions := make(map[int]prQueuePosition, len(items))
	for _, branchItems := range byBase {
		sort.Slice(branchItems, func(i, j int) bool {
			return queuePositionLess(branchItems[i], branchItems[j], batchPosByID)
		})
		total := len(branchItems)
		for idx, it := range branchItems {
			positions[it.PRNumber] = prQueuePosition{
				Position:   idx + 1,
				Total:      total,
				AheadCount: idx,
			}
		}
	}
	return positions
}

func queuePositionLess(a, b domain.QueueItem, batchPosByID map[string]int) bool {
	rankA, rankB := queueStateRank(a.State), queueStateRank(b.State)
	if rankA != rankB {
		return rankA < rankB
	}
	if a.State.IsActive() && b.State.IsActive() {
		posA, hasA := batchPosByID[a.BatchID]
		posB, hasB := batchPosByID[b.BatchID]
		if hasA && hasB && posA != posB {
			return posA < posB
		}
		if !a.PromotedAt.Equal(b.PromotedAt) && !a.PromotedAt.IsZero() && !b.PromotedAt.IsZero() {
			return a.PromotedAt.Before(b.PromotedAt)
		}
	}
	return domain.PriorityLess(a, b)
}

func queueStateRank(s domain.QueueState) int {
	switch {
	case s.IsActive():
		return 0
	case s == domain.StateQueued:
		return 1
	default:
		return 2
	}
}

type prStatusMeta struct {
	QueuePosition int
	QueueTotal    int
	ActiveFreeze  *domain.FreezeWindow
	EstimatedWait time.Duration
}

func renderPRStatusCard(
	item domain.QueueItem,
	batch *domain.QueueBatch,
	meta prStatusMeta,
	now time.Time,
	reconcileSec int,
) string {
	text := renderPRStatusText(item, batch, now, reconcileSec)
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n**MergeRail queue status:** %s.", prStatusMarker, text)

	if (item.State == domain.StateQueued || item.State == domain.StateWaitingDep) &&
		meta.QueuePosition > 0 && meta.QueueTotal > 0 {
		fmt.Fprintf(&b, "\n\nQueue position: #%d of %d", meta.QueuePosition, meta.QueueTotal)
	}
	if item.State == domain.StateWaitingDep && len(item.DependsOn) > 0 {
		fmt.Fprintf(&b, "\n\nDepends-On: %s", formatDependsOnRefs(item.DependsOn))
	}
	if !item.State.IsTerminal() {
		if line := formatFreezeStatusLine(meta.ActiveFreeze); line != "" {
			fmt.Fprintf(&b, "\n\n%s", line)
		}
		if eta := formatETADuration(meta.EstimatedWait); eta != "" {
			fmt.Fprintf(&b, "\n\nEstimated merge time: %s", eta)
		}
	}
	if head := prStatusSHA(item.HeadSHA); head != "" {
		fmt.Fprintf(&b, "\n\nHead: `%s`", head)
	}
	if !item.State.IsTerminal() && batch != nil {
		if line := formatCandidateStatusLine(batch); line != "" {
			fmt.Fprintf(&b, "\n\n%s", line)
		}
	}
	b.WriteByte('\n')
	return b.String()
}

func formatFreezeStatusLine(fw *domain.FreezeWindow) string {
	if fw == nil {
		return ""
	}
	name := sanitizeInlineText(fw.Name)
	if name == "" {
		return ""
	}
	if reason := sanitizeInlineText(fw.Reason); reason != "" {
		return fmt.Sprintf("Merge freeze: %s — %s", name, reason)
	}
	return fmt.Sprintf("Merge freeze: %s", name)
}

func formatCandidateStatusLine(batch *domain.QueueBatch) string {
	var ref string
	if strings.TrimSpace(batch.ID) != "" {
		ref = domain.FormatCandidateRef(batch.ID)
		if batch.TrainPosition > 0 || batch.InitialTrainPosition > 0 {
			ref = fmt.Sprintf("%s · train #%d", ref, batch.TrainPosition)
		}
	}
	sha := prStatusSHA(batch.BatchHeadSHA)
	switch {
	case ref != "" && sha != "":
		return fmt.Sprintf("Candidate: %s (`%s`)", ref, sha)
	case ref != "":
		return fmt.Sprintf("Candidate: %s", ref)
	case sha != "":
		return fmt.Sprintf("Candidate: `%s`", sha)
	default:
		return ""
	}
}

func formatDependsOnRefs(deps []int) string {
	sorted := append([]int(nil), deps...)
	sort.Ints(sorted)
	parts := make([]string, len(sorted))
	for i, n := range sorted {
		parts[i] = fmt.Sprintf("#%d", n)
	}
	return strings.Join(parts, ", ")
}

func sanitizeInlineText(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}
