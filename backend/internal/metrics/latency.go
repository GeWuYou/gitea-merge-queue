package metrics

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/store"
)

// Percentile returns the nearest-rank p-th percentile (0 < p <= 100) from samples.
// Returns 0 when samples is empty. The input slice is not mutated.
func Percentile(samples []int, p float64) int {
	if len(samples) == 0 {
		return 0
	}
	sorted := make([]int, len(samples))
	copy(sorted, samples)
	sort.Ints(sorted)
	return percentileSorted(sorted, p)
}

// P50 returns the 50th percentile (median) of samples.
func P50(samples []int) int {
	return Percentile(samples, 50)
}

// P95 returns the 95th percentile of samples.
func P95(samples []int) int {
	return Percentile(samples, 95)
}

func percentileSorted(sorted []int, p float64) int {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[n-1]
	}
	idx := int(math.Ceil(p/100.0*float64(n))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return sorted[idx]
}

// OldestQueuedAgeSeconds returns the age in seconds of the oldest QUEUED or WAITING_DEP item.
func OldestQueuedAgeSeconds(openItems []domain.QueueItem, now time.Time) int {
	oldest := 0
	for _, it := range openItems {
		if it.State != domain.StateQueued && it.State != domain.StateWaitingDep {
			continue
		}
		if it.EnqueuedAt.IsZero() {
			continue
		}
		age := int(now.Sub(it.EnqueuedAt).Seconds())
		if age > oldest {
			oldest = age
		}
	}
	return oldest
}

func writeLatencyMetrics(b *strings.Builder, completed30d []store.CompletedDurationSample, openItems []domain.QueueItem, now time.Time) {
	var leadSamples, waitSamples, ciSamples []int
	var leadSum, waitSum, ciSum int
	for _, it := range completed30d {
		if it.State != domain.StateMerged || !it.MergedByQueue {
			continue
		}
		if sec := it.LeadTimeSec(); sec != nil {
			leadSamples = append(leadSamples, *sec)
			leadSum += *sec
		}
		if sec := it.WaitTimeSec(); sec != nil {
			waitSamples = append(waitSamples, *sec)
			waitSum += *sec
		}
		if sec := it.CITimeSec(); sec != nil {
			ciSamples = append(ciSamples, *sec)
			ciSum += *sec
		}
	}
	if len(leadSamples) > 0 {
		sort.Ints(leadSamples)
		avg := float64(leadSum) / float64(len(leadSamples))
		p50 := percentileSorted(leadSamples, 50)
		p95 := percentileSorted(leadSamples, 95)
		fmt.Fprintf(b, "# HELP mergerail_lead_time_seconds_avg Average end-to-end merge lead time in seconds (30d).\n")
		fmt.Fprintf(b, "# TYPE mergerail_lead_time_seconds_avg gauge\n")
		fmt.Fprintf(b, "mergerail_lead_time_seconds_avg %.1f\n", avg)
		fmt.Fprintf(b, "# HELP mergerail_lead_time_seconds_p50 Median (P50) end-to-end merge lead time in seconds (30d).\n")
		fmt.Fprintf(b, "# TYPE mergerail_lead_time_seconds_p50 gauge\n")
		fmt.Fprintf(b, "mergerail_lead_time_seconds_p50 %d\n", p50)
		fmt.Fprintf(b, "# HELP mergerail_lead_time_p95_seconds P95 end-to-end merge lead time in seconds (30d).\n")
		fmt.Fprintf(b, "# TYPE mergerail_lead_time_p95_seconds gauge\n")
		fmt.Fprintf(b, "mergerail_lead_time_p95_seconds %d\n", p95)
	}
	if len(waitSamples) > 0 {
		sort.Ints(waitSamples)
		fmt.Fprintf(b, "# HELP mergerail_wait_time_seconds_avg Average queue wait time before promotion in seconds (30d).\n")
		fmt.Fprintf(b, "# TYPE mergerail_wait_time_seconds_avg gauge\n")
		fmt.Fprintf(b, "mergerail_wait_time_seconds_avg %.1f\n", float64(waitSum)/float64(len(waitSamples)))
		fmt.Fprintf(b, "# HELP mergerail_wait_time_p50_seconds Median (P50) queue wait time before promotion in seconds (30d).\n")
		fmt.Fprintf(b, "# TYPE mergerail_wait_time_p50_seconds gauge\n")
		fmt.Fprintf(b, "mergerail_wait_time_p50_seconds %d\n", percentileSorted(waitSamples, 50))
		fmt.Fprintf(b, "# HELP mergerail_wait_time_p95_seconds P95 queue wait time before promotion in seconds (30d).\n")
		fmt.Fprintf(b, "# TYPE mergerail_wait_time_p95_seconds gauge\n")
		fmt.Fprintf(b, "mergerail_wait_time_p95_seconds %d\n", percentileSorted(waitSamples, 95))
	}
	if len(ciSamples) > 0 {
		sort.Ints(ciSamples)
		fmt.Fprintf(b, "# HELP mergerail_ci_time_seconds_avg Average CI verification time in seconds (30d).\n")
		fmt.Fprintf(b, "# TYPE mergerail_ci_time_seconds_avg gauge\n")
		fmt.Fprintf(b, "mergerail_ci_time_seconds_avg %.1f\n", float64(ciSum)/float64(len(ciSamples)))
		fmt.Fprintf(b, "# HELP mergerail_ci_time_p50_seconds Median (P50) CI verification time in seconds (30d).\n")
		fmt.Fprintf(b, "# TYPE mergerail_ci_time_p50_seconds gauge\n")
		fmt.Fprintf(b, "mergerail_ci_time_p50_seconds %d\n", percentileSorted(ciSamples, 50))
		fmt.Fprintf(b, "# HELP mergerail_ci_time_p95_seconds P95 CI verification time in seconds (30d).\n")
		fmt.Fprintf(b, "# TYPE mergerail_ci_time_p95_seconds gauge\n")
		fmt.Fprintf(b, "mergerail_ci_time_p95_seconds %d\n", percentileSorted(ciSamples, 95))
	}

	oldestAge := OldestQueuedAgeSeconds(openItems, now)
	fmt.Fprintf(b, "# HELP mergerail_oldest_queued_age_seconds Age in seconds of the oldest currently QUEUED or WAITING_DEP pull request.\n")
	fmt.Fprintf(b, "# TYPE mergerail_oldest_queued_age_seconds gauge\n")
	fmt.Fprintf(b, "mergerail_oldest_queued_age_seconds %d\n", oldestAge)
}
