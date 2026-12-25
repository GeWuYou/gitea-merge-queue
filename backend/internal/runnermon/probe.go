package runnermon

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/GeWuYou/mergerail/internal/forge"
)

const maxRepoProbeWorkers = 6

type repoTarget struct {
	owner string
	repo  string
}

type orgProbeResult struct {
	runners []forge.ActionRunner
	ok      bool
}

type repoProbeResult struct {
	runners   []forge.ActionRunner
	runnersOK bool
	queued    []forge.ActionQueuedJob
	running   []forge.ActionQueuedJob
	recent    []forge.ActionQueuedJob
	jobsOK    bool
}

func (m *Monitor) probeOrgAndRepos(ctx context.Context, now time.Time) Snapshot {
	managed := m.managedRepos(ctx)
	if len(managed) == 0 {
		return unavailableSnapshot(now)
	}
	orgs, repos := collectProbeTargets(managed)
	if len(repos) == 0 {
		return unavailableSnapshot(now)
	}
	orgResults, repoResults := m.runParallelProbes(ctx, orgs, repos)
	return assembleProbeSnapshot(now, orgResults, repoResults)
}

func (m *Monitor) runParallelProbes(ctx context.Context, orgs []string, repos []repoTarget) ([]orgProbeResult, []repoProbeResult) {
	orgResults := make([]orgProbeResult, len(orgs))
	repoResults := make([]repoProbeResult, len(repos))
	sem := make(chan struct{}, maxRepoProbeWorkers)
	var wg sync.WaitGroup
	for i, owner := range orgs {
		wg.Add(1)
		go func(idx int, org string) {
			defer wg.Done()
			if !acquireProbeSlot(ctx, sem) {
				return
			}
			defer func() { <-sem }()
			if runners, err := m.inspector.ListOrgRunners(ctx, org); err == nil {
				orgResults[idx] = orgProbeResult{runners: runners, ok: true}
			}
		}(i, owner)
	}
	for i, target := range repos {
		wg.Add(1)
		go func(idx int, tgt repoTarget) {
			defer wg.Done()
			if !acquireProbeSlot(ctx, sem) {
				return
			}
			defer func() { <-sem }()
			repoResults[idx] = m.probeSingleRepo(ctx, tgt.owner, tgt.repo)
		}(i, target)
	}
	wg.Wait()
	return orgResults, repoResults
}

func acquireProbeSlot(ctx context.Context, sem chan struct{}) bool {
	select {
	case sem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func assembleProbeSnapshot(now time.Time, orgResults []orgProbeResult, repoResults []repoProbeResult) Snapshot {
	var (
		directRunners   []forge.ActionRunner
		directRunnersOK bool
		queuedJobs      []forge.ActionQueuedJob
		runningJobs     []forge.ActionQueuedJob
		recentJobs      []forge.ActionQueuedJob
		jobsOK          bool
	)
	for _, res := range orgResults {
		if res.ok {
			directRunnersOK = true
			directRunners = append(directRunners, res.runners...)
		}
	}
	for _, res := range repoResults {
		if res.runnersOK {
			directRunnersOK = true
			directRunners = append(directRunners, res.runners...)
		}
		if res.jobsOK {
			jobsOK = true
			queuedJobs = append(queuedJobs, res.queued...)
			runningJobs = append(runningJobs, res.running...)
			recentJobs = append(recentJobs, res.recent...)
		}
	}
	if directRunnersOK {
		return buildSnapshot(ScopeOrgRepo, now, directRunners, queuedJobs, runningJobs)
	}
	if jobsOK {
		observed := synthesizeObservedRunners(now, runningJobs, recentJobs, queuedJobs)
		return buildSnapshot(ScopeRepoJobsOnly, now, observed, queuedJobs, runningJobs)
	}
	return unavailableSnapshot(now)
}

func (m *Monitor) probeSingleRepo(ctx context.Context, owner, repo string) repoProbeResult {
	var res repoProbeResult
	if repoRunners, err := m.inspector.ListRepoRunners(ctx, owner, repo); err == nil {
		res.runnersOK = true
		res.runners = repoRunners
	}
	if q, err := m.inspector.ListRepoJobs(ctx, owner, repo, "queued", 50); err == nil {
		res.jobsOK = true
		res.queued = q
	}
	if r, err := m.inspector.ListRepoJobs(ctx, owner, repo, "in_progress", 50); err == nil {
		res.jobsOK = true
		res.running = r
	}
	if recent, err := m.inspector.ListRepoJobs(ctx, owner, repo, "", 20); err == nil {
		res.jobsOK = true
		res.recent = recent
	}
	return res
}

func collectProbeTargets(managed []string) ([]string, []repoTarget) {
	seenOrgs := make(map[string]struct{})
	orgs := make([]string, 0)
	repos := make([]repoTarget, 0, len(managed))
	for _, fullName := range managed {
		owner, repo, ok := splitRepo(fullName)
		if !ok {
			continue
		}
		orgKey := strings.ToLower(owner)
		if _, seen := seenOrgs[orgKey]; !seen {
			seenOrgs[orgKey] = struct{}{}
			orgs = append(orgs, owner)
		}
		repos = append(repos, repoTarget{owner: owner, repo: repo})
	}
	return orgs, repos
}
