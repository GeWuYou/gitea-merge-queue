package scheduler

import (
	"sort"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
)

const (
	maxBatchTimeoutRetries   = 1
	maxBatchTimeoutRetryKeys = 256
)

func batchTimeoutRetryKey(batch domain.QueueBatch, itemByPR map[int]domain.QueueItem) string {
	type memberKey struct {
		pr  int
		sha string
	}
	members := make([]memberKey, 0, len(batch.MemberPRs))
	for _, prNum := range batch.MemberPRs {
		sha := ""
		if it, ok := itemByPR[prNum]; ok {
			sha = it.HeadSHA
		}
		if sha == "" {
			sha = batch.MemberCommits[prNum]
		}
		members = append(members, memberKey{
			pr:  prNum,
			sha: strings.ToLower(strings.TrimSpace(sha)),
		})
	}
	sort.Slice(members, func(i, j int) bool {
		return members[i].pr < members[j].pr
	})

	var b strings.Builder
	b.WriteString(strings.ToLower(batch.RepoFullName))
	b.WriteByte('\x00')
	b.WriteString(batch.BaseBranch)
	for _, m := range members {
		b.WriteByte('\x00')
		b.WriteString(strconv.Itoa(m.pr))
		b.WriteByte(':')
		b.WriteString(m.sha)
	}
	return b.String()
}

func (e *Engine) recordBatchTimeoutRetry(batch domain.QueueBatch, itemByPR map[int]domain.QueueItem) int {
	ts := e.ensureTrainState()
	key := batchTimeoutRetryKey(batch, itemByPR)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.batchTimeoutRetries == nil {
		ts.batchTimeoutRetries = make(map[string]int)
	}
	if _, exists := ts.batchTimeoutRetries[key]; !exists && len(ts.batchTimeoutRetries) >= maxBatchTimeoutRetryKeys {
		clear(ts.batchTimeoutRetries)
	}
	ts.batchTimeoutRetries[key]++
	return ts.batchTimeoutRetries[key]
}

func (e *Engine) clearBatchTimeoutRetry(batch domain.QueueBatch, itemByPR map[int]domain.QueueItem) {
	ts := e.ensureTrainState()
	key := batchTimeoutRetryKey(batch, itemByPR)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	delete(ts.batchTimeoutRetries, key)
}

func (e *Engine) clearBatchTimeoutRetriesForBranch(fullName, baseBranch string) {
	ts := e.ensureTrainState()
	prefix := strings.ToLower(fullName) + "\x00" + baseBranch + "\x00"
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for k := range ts.batchTimeoutRetries {
		if strings.HasPrefix(k, prefix) {
			delete(ts.batchTimeoutRetries, k)
		}
	}
}
