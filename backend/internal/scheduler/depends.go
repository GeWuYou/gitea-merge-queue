package scheduler

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

var dependsLineRe = regexp.MustCompile(`(?im)^\s*depends-on\s*:\s*(.+)$`)
var prRefRe = regexp.MustCompile(`#(\d+)\b`)

// stripMarkdownFencedCodeBlocks removes triple-backtick and triple-tilde fenced
// code blocks so examples inside PR descriptions are not parsed as directives.
func stripMarkdownFencedCodeBlocks(body string) string {
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	var fenceChar byte
	var fenceLen int
	for _, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if fenceLen == 0 {
			if ch, n := parseFencePrefix(trimmed); n >= 3 {
				fenceChar = ch
				fenceLen = n
				continue
			}
			out = append(out, line)
			continue
		}
		if ch, n := parseFencePrefix(trimmed); ch == fenceChar && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
			fenceChar = 0
			fenceLen = 0
		}
	}
	return strings.Join(out, "\n")
}

func parseFencePrefix(s string) (byte, int) {
	if len(s) < 3 {
		return 0, 0
	}
	ch := s[0]
	if ch != '`' && ch != '~' {
		return 0, 0
	}
	n := 0
	for n < len(s) && s[n] == ch {
		n++
	}
	return ch, n
}

func isRepoQualifiedHashPrefix(line string, hashIdx int) bool {
	if hashIdx <= 0 {
		return false
	}
	prev := line[hashIdx-1]
	return (prev >= 'a' && prev <= 'z') ||
		(prev >= 'A' && prev <= 'Z') ||
		(prev >= '0' && prev <= '9') ||
		prev == '_' || prev == '-' || prev == '/' || prev == '.'
}

// ParseDependsOn extracts unique, sorted local pull request numbers referenced via
// "Depends-On: #123", ignoring Markdown fenced code blocks and cross-repo references.
func ParseDependsOn(body string, selfPR int) []int {
	if body == "" {
		return nil
	}
	cleaned := stripMarkdownFencedCodeBlocks(body)
	seen := make(map[int]struct{})
	for _, m := range dependsLineRe.FindAllStringSubmatch(cleaned, -1) {
		if len(m) < 2 {
			continue
		}
		val := m[1]
		for _, loc := range prRefRe.FindAllStringSubmatchIndex(val, -1) {
			if len(loc) < 4 {
				continue
			}
			if isRepoQualifiedHashPrefix(val, loc[0]) {
				continue
			}
			n, err := strconv.Atoi(val[loc[2]:loc[3]])
			if err != nil || n <= 0 || n == selfPR {
				continue
			}
			seen[n] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]int, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

type depEvalStatus int

const (
	depAllMerged depEvalStatus = iota
	depWaiting
	depDeadlocked
)

func (e *Engine) evaluateDependencies(
	ctx context.Context,
	owner, repo string,
	deps []int,
	openPRs map[int]forge.PullRequest,
) (depEvalStatus, string) {
	if len(deps) == 0 {
		return depAllMerged, ""
	}
	hasPending := false
	for _, depNum := range deps {
		if _, isOpen := openPRs[depNum]; isOpen {
			hasPending = true
			continue
		}
		pr, err := e.forge.GetPull(ctx, owner, repo, depNum)
		if errors.Is(err, domain.ErrNotFound) {
			return depDeadlocked, fmt.Sprintf("Depends-On PR #%d was not found", depNum)
		}
		if err != nil {
			hasPending = true
			continue
		}
		if pr.Merged {
			continue
		}
		if strings.EqualFold(pr.State, "closed") {
			return depDeadlocked, fmt.Sprintf("Depends-On PR #%d was closed without being merged", depNum)
		}
		hasPending = true
	}
	if hasPending {
		return depWaiting, ""
	}
	return depAllMerged, ""
}

// detectDependencyCycles finds every tracked item whose Depends-On chain forms or enters a cycle.
func detectDependencyCycles(itemByPR map[int]domain.QueueItem) map[int]string {
	reasons := make(map[int]string)
	prNums := make([]int, 0, len(itemByPR))
	for prNum := range itemByPR {
		prNums = append(prNums, prNum)
	}
	sort.Ints(prNums)

	for _, start := range prNums {
		if cycle := findCycleFrom(start, itemByPR); len(cycle) > 0 {
			parts := make([]string, len(cycle))
			for i, n := range cycle {
				parts[i] = fmt.Sprintf("#%d", n)
			}
			reasons[start] = fmt.Sprintf("Depends-On cycle detected (%s)", strings.Join(parts, " -> "))
		}
	}
	return reasons
}

func findCycleFrom(start int, itemByPR map[int]domain.QueueItem) []int {
	var path []int
	inPath := make(map[int]int)
	visited := make(map[int]bool)

	var dfs func(cur int) []int
	dfs = func(cur int) []int {
		it, ok := itemByPR[cur]
		if !ok || len(it.DependsOn) == 0 {
			return nil
		}
		inPath[cur] = len(path)
		path = append(path, cur)
		for _, dep := range it.DependsOn {
			if idx, cyc := inPath[dep]; cyc {
				out := append([]int(nil), path[idx:]...)
				out = append(out, dep)
				return out
			}
			if visited[dep] {
				continue
			}
			if found := dfs(dep); len(found) > 0 {
				return found
			}
		}
		delete(inPath, cur)
		path = path[:len(path)-1]
		visited[cur] = true
		return nil
	}
	return dfs(start)
}

// reconcileDependencies symmetrically enforces Depends-On transitions:
//   - WAITING_DEP -> QUEUED once all dependencies merge
//   - QUEUED -> WAITING_DEP if newly parsed dependencies are unmerged
//   - Ejects cleanly with actionable LastError on dependency cycles, closed-unmerged PRs, or 404 PRs
func (e *Engine) reconcileDependencies(
	ctx context.Context,
	owner, repo string,
	eff domain.EffectivePolicy,
	prByNum map[int]forge.PullRequest,
	itemByPR map[int]domain.QueueItem,
) {
	cycleReasons := detectDependencyCycles(itemByPR)
	prNums := make([]int, 0, len(itemByPR))
	for prNum := range itemByPR {
		prNums = append(prNums, prNum)
	}
	sort.Ints(prNums)

	for _, prNum := range prNums {
		it, ok := itemByPR[prNum]
		if !ok || (it.State != domain.StateWaitingDep && it.State != domain.StateQueued) {
			continue
		}
		if reason, inCycle := cycleReasons[prNum]; inCycle {
			e.eject(ctx, owner, repo, eff, it, domain.EjectOther, reason, "")
			delete(itemByPR, prNum)
			continue
		}
		status, reason := e.evaluateDependencies(ctx, owner, repo, it.DependsOn, prByNum)
		switch status {
		case depDeadlocked:
			e.eject(ctx, owner, repo, eff, it, domain.EjectOther, reason, "")
			delete(itemByPR, prNum)
		case depAllMerged:
			if it.State == domain.StateWaitingDep {
				clearItemLastError(&it)
				e.transitionLocalized(ctx, &it, domain.StateQueued, domain.QueueEventDependenciesSatisfied, "All Depends-On pull requests merged", "event_msg.dependencies_satisfied", nil)
				itemByPR[prNum] = it
			}
		case depWaiting:
			if it.State == domain.StateQueued {
				e.transitionLocalized(ctx, &it, domain.StateWaitingDep, domain.QueueEventDependenciesChanged, "PR dependencies changed; waiting for Depends-On pull requests", "event_msg.dependencies_changed", nil)
				itemByPR[prNum] = it
			}
		}
	}
}
