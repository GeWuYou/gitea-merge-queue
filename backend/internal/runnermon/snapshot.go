package runnermon

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/forge"
)

type observedRunnerAcc struct {
	runner forge.ActionRunner
	labels map[string]struct{}
}

func synthesizeObservedRunners(now time.Time, runningJobs, recentJobs, queuedJobs []forge.ActionQueuedJob) []forge.ActionRunner {
	byID := make(map[int64]*observedRunnerAcc)
	for _, j := range runningJobs {
		absorbObservedJob(byID, now, j, true)
	}
	for _, j := range recentJobs {
		absorbObservedJob(byID, now, j, j.Status == "in_progress")
	}
	for _, j := range queuedJobs {
		absorbObservedJob(byID, now, j, false)
	}
	return finalizeObservedRunners(now, byID)
}

func absorbObservedJob(byID map[int64]*observedRunnerAcc, now time.Time, job forge.ActionQueuedJob, busy bool) {
	if job.RunnerID <= 0 {
		return
	}
	entry := getOrCreateObservedAcc(byID, job)
	updateObservedRunnerTiming(&entry.runner, now, job, busy)
	for _, lbl := range job.Labels {
		if norm := strings.TrimSpace(lbl); norm != "" {
			entry.labels[norm] = struct{}{}
		}
	}
}

func getOrCreateObservedAcc(byID map[int64]*observedRunnerAcc, job forge.ActionQueuedJob) *observedRunnerAcc {
	if entry, ok := byID[job.RunnerID]; ok {
		defaultName := fmt.Sprintf("runner-%d", job.RunnerID)
		if entry.runner.Name == defaultName && strings.TrimSpace(job.RunnerName) != "" {
			entry.runner.Name = strings.TrimSpace(job.RunnerName)
		}
		return entry
	}
	name := strings.TrimSpace(job.RunnerName)
	if name == "" {
		name = fmt.Sprintf("runner-%d", job.RunnerID)
	}
	entry := &observedRunnerAcc{
		runner: forge.ActionRunner{
			ID:           job.RunnerID,
			Name:         name,
			Scope:        "observed",
			ObservedOnly: true,
		},
		labels: make(map[string]struct{}),
	}
	byID[job.RunnerID] = entry
	return entry
}

func updateObservedRunnerTiming(runner *forge.ActionRunner, now time.Time, job forge.ActionQueuedJob, busy bool) {
	if busy || job.Status == "in_progress" {
		runner.Busy = true
		if now.After(runner.LastOnline) {
			runner.LastOnline = now
		}
	}
	for _, ts := range []time.Time{job.StartedAt, job.CreatedAt} {
		if !ts.IsZero() && ts.After(runner.LastOnline) {
			runner.LastOnline = ts
		}
	}
}

func finalizeObservedRunners(now time.Time, byID map[int64]*observedRunnerAcc) []forge.ActionRunner {
	out := make([]forge.ActionRunner, 0, len(byID))
	for _, entry := range byID {
		labels := make([]string, 0, len(entry.labels))
		for lbl := range entry.labels {
			labels = append(labels, lbl)
		}
		sort.Strings(labels)
		entry.runner.Labels = labels
		online := entry.runner.Busy || (!entry.runner.LastOnline.IsZero() && now.Sub(entry.runner.LastOnline) <= observedOnlineWindow)
		entry.runner.Online = online
		if online {
			entry.runner.Status = "online"
		} else {
			entry.runner.Status = "unverified"
		}
		out = append(out, entry.runner)
	}
	return out
}

func buildSnapshot(scope string, now time.Time, rawRunners []forge.ActionRunner, rawQueued, rawRunning []forge.ActionQueuedJob) Snapshot {
	runners := dedupAndSortRunners(now, rawRunners)
	queued := dedupJobs(rawQueued)
	running := dedupJobs(rawRunning)

	snap := Snapshot{
		ProbeScope:    scope,
		ObservedAt:    now,
		Runners:       runners,
		LabelBacklogs: []LabelBacklog{},
		RepoBacklogs:  []RepoBacklog{},
	}

	labelMap := make(map[string]*LabelBacklog)
	repoMap := make(map[string]*RepoBacklog)

	accumulateRunners(&snap, runners, labelMap)
	accumulateJobs(&snap, now, queued, running, labelMap, repoMap)
	finalizeBacklogs(&snap, labelMap, repoMap)
	return snap
}

func accumulateRunners(snap *Snapshot, runners []RunnerView, labelMap map[string]*LabelBacklog) {
	for _, r := range runners {
		if r.Online {
			snap.OnlineCount++
		} else if !r.ObservedOnly {
			snap.OfflineCount++
		}
		if r.Stale {
			snap.StaleCount++
		}
		for _, lbl := range r.Labels {
			lb := ensureLabelBacklog(labelMap, lbl)
			if lb == nil {
				continue
			}
			if r.Online {
				lb.OnlineRunners++
			}
			if r.Busy {
				lb.BusyRunners++
			}
		}
	}
}

func accumulateJobs(
	snap *Snapshot,
	now time.Time,
	queued, running []forge.ActionQueuedJob,
	labelMap map[string]*LabelBacklog,
	repoMap map[string]*RepoBacklog,
) {
	for _, j := range queued {
		accumulateQueuedJob(snap, now, j, labelMap, repoMap)
	}
	for _, j := range running {
		accumulateRunningJob(snap, j, labelMap, repoMap)
	}
}

func accumulateQueuedJob(
	snap *Snapshot,
	now time.Time,
	j forge.ActionQueuedJob,
	labelMap map[string]*LabelBacklog,
	repoMap map[string]*RepoBacklog,
) {
	snap.WaitingJobsTotal++
	waitSec := 0
	if !j.CreatedAt.IsZero() && now.After(j.CreatedAt) {
		waitSec = int(now.Sub(j.CreatedAt).Seconds())
	}
	if waitSec > snap.MaxWaitSec {
		snap.MaxWaitSec = waitSec
	}
	if rb := ensureRepoBacklog(repoMap, j.RepoFullName); rb != nil {
		rb.WaitingJobs++
		if waitSec > rb.MaxWaitSec {
			rb.MaxWaitSec = waitSec
		}
	}
	for _, lbl := range j.Labels {
		if lb := ensureLabelBacklog(labelMap, lbl); lb != nil {
			lb.WaitingJobs++
			if waitSec > lb.MaxWaitSec {
				lb.MaxWaitSec = waitSec
			}
		}
	}
}

func accumulateRunningJob(
	snap *Snapshot,
	j forge.ActionQueuedJob,
	labelMap map[string]*LabelBacklog,
	repoMap map[string]*RepoBacklog,
) {
	snap.RunningJobsTotal++
	if rb := ensureRepoBacklog(repoMap, j.RepoFullName); rb != nil {
		rb.RunningJobs++
	}
	for _, lbl := range j.Labels {
		if lb := ensureLabelBacklog(labelMap, lbl); lb != nil {
			lb.RunningJobs++
		}
	}
}

func finalizeBacklogs(snap *Snapshot, labelMap map[string]*LabelBacklog, repoMap map[string]*RepoBacklog) {
	for _, lb := range labelMap {
		snap.LabelBacklogs = append(snap.LabelBacklogs, *lb)
	}
	sort.Slice(snap.LabelBacklogs, func(i, j int) bool {
		if snap.LabelBacklogs[i].WaitingJobs != snap.LabelBacklogs[j].WaitingJobs {
			return snap.LabelBacklogs[i].WaitingJobs > snap.LabelBacklogs[j].WaitingJobs
		}
		if snap.LabelBacklogs[i].RunningJobs != snap.LabelBacklogs[j].RunningJobs {
			return snap.LabelBacklogs[i].RunningJobs > snap.LabelBacklogs[j].RunningJobs
		}
		return snap.LabelBacklogs[i].Label < snap.LabelBacklogs[j].Label
	})

	for _, rb := range repoMap {
		snap.RepoBacklogs = append(snap.RepoBacklogs, *rb)
	}
	sort.Slice(snap.RepoBacklogs, func(i, j int) bool {
		if snap.RepoBacklogs[i].WaitingJobs != snap.RepoBacklogs[j].WaitingJobs {
			return snap.RepoBacklogs[i].WaitingJobs > snap.RepoBacklogs[j].WaitingJobs
		}
		if snap.RepoBacklogs[i].RunningJobs != snap.RepoBacklogs[j].RunningJobs {
			return snap.RepoBacklogs[i].RunningJobs > snap.RepoBacklogs[j].RunningJobs
		}
		return snap.RepoBacklogs[i].RepoFullName < snap.RepoBacklogs[j].RepoFullName
	})
}

func ensureLabelBacklog(m map[string]*LabelBacklog, raw string) *LabelBacklog {
	lbl := strings.TrimSpace(raw)
	if lbl == "" {
		return nil
	}
	lb, ok := m[lbl]
	if !ok {
		lb = &LabelBacklog{Label: lbl}
		m[lbl] = lb
	}
	return lb
}

func ensureRepoBacklog(m map[string]*RepoBacklog, raw string) *RepoBacklog {
	repo := strings.TrimSpace(raw)
	if repo == "" {
		return nil
	}
	key := strings.ToLower(repo)
	rb, ok := m[key]
	if !ok {
		rb = &RepoBacklog{RepoFullName: repo}
		m[key] = rb
	}
	return rb
}

func dedupAndSortRunners(now time.Time, raw []forge.ActionRunner) []RunnerView {
	byKey := make(map[string]RunnerView, len(raw))
	for _, r := range raw {
		key := runnerDedupKey(r)
		view := toRunnerView(now, r)
		if existing, ok := byKey[key]; ok && keepExistingRunner(existing, view) {
			continue
		}
		byKey[key] = view
	}
	out := make([]RunnerView, 0, len(byKey))
	for _, r := range byKey {
		out = append(out, r)
	}
	sortRunnerViews(out)
	return out
}

func runnerDedupKey(r forge.ActionRunner) string {
	if r.ID > 0 {
		return fmt.Sprintf("id:%d", r.ID)
	}
	return "name:" + strings.ToLower(strings.TrimSpace(r.Name))
}

func toRunnerView(now time.Time, r forge.ActionRunner) RunnerView {
	labels := append([]string(nil), r.Labels...)
	if labels == nil {
		labels = []string{}
	}
	sort.Strings(labels)
	stale := !r.ObservedOnly && !r.Online && !r.LastOnline.IsZero() && now.Sub(r.LastOnline) > staleOfflineDuration
	return RunnerView{
		ID:           r.ID,
		Name:         r.Name,
		Scope:        r.Scope,
		Labels:       labels,
		Status:       r.Status,
		Busy:         r.Busy,
		Online:       r.Online,
		Stale:        stale,
		Ephemeral:    r.Ephemeral,
		Version:      r.Version,
		LastOnline:   r.LastOnline,
		ObservedOnly: r.ObservedOnly,
	}
}

func keepExistingRunner(existing, candidate RunnerView) bool {
	if existing.Online && !candidate.Online {
		return true
	}
	return !existing.ObservedOnly && candidate.ObservedOnly
}

func sortRunnerViews(out []RunnerView) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].Online != out[j].Online {
			return out[i].Online
		}
		if out[i].Busy != out[j].Busy {
			return out[i].Busy
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
}

func dedupJobs(raw []forge.ActionQueuedJob) []forge.ActionQueuedJob {
	seen := make(map[int64]struct{}, len(raw))
	out := make([]forge.ActionQueuedJob, 0, len(raw))
	for _, j := range raw {
		if j.ID > 0 {
			if _, dup := seen[j.ID]; dup {
				continue
			}
			seen[j.ID] = struct{}{}
		}
		out = append(out, j)
	}
	return out
}
