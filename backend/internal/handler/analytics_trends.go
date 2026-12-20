package handler

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/domain"
)

func buildAnalyticsTrends(
	window string,
	nowUTC time.Time,
	firstAt *time.Time,
	tzOffsetMin int,
	events []domain.AuditEvent,
) (string, []generated.AnalyticsTrendPoint) {
	loc := time.FixedZone("client", tzOffsetMin*60)
	nowLocal := nowUTC.In(loc)
	unit, starts := buildTrendBucketStarts(window, nowLocal, firstAt, loc)

	points := make([]generated.AnalyticsTrendPoint, len(starts))
	bucketIndex := make(map[int64]int, len(starts))
	for i, st := range starts {
		points[i] = generated.AnalyticsTrendPoint{
			BucketStart: st.UTC(),
			Label:       formatTrendBucketLabel(unit, st, i == 0),
		}
		bucketIndex[st.Unix()] = i
	}

	for _, ev := range events {
		key := trendBucketKey(unit, ev.CreatedAt.In(loc), loc)
		idx, ok := bucketIndex[key.Unix()]
		if !ok {
			continue
		}
		incrementTrendPoint(&points[idx], ev.Kind)
	}
	return unit, points
}

func buildTrendBucketStarts(window string, nowLocal time.Time, firstAt *time.Time, loc *time.Location) (string, []time.Time) {
	switch window {
	case "24h":
		endHour := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), nowLocal.Hour(), 0, 0, 0, loc)
		starts := make([]time.Time, 24)
		for i := range 24 {
			starts[i] = endHour.Add(time.Duration(i-23) * time.Hour)
		}
		return "hour", starts
	case "7d":
		return "day", trailingDayStarts(nowLocal, 7, loc)
	case "30d":
		return "day", trailingDayStarts(nowLocal, 30, loc)
	default: // "all"
		return allWindowBucketStarts(nowLocal, firstAt, loc)
	}
}

func trailingDayStarts(nowLocal time.Time, count int, loc *time.Location) []time.Time {
	today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	starts := make([]time.Time, count)
	for i := range count {
		starts[i] = today.AddDate(0, 0, i-(count-1))
	}
	return starts
}

func allWindowBucketStarts(nowLocal time.Time, firstAt *time.Time, loc *time.Location) (string, []time.Time) {
	today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	startDay := today.AddDate(0, 0, -29)
	if firstAt != nil && !firstAt.IsZero() {
		fl := firstAt.In(loc)
		fd := time.Date(fl.Year(), fl.Month(), fl.Day(), 0, 0, 0, 0, loc)
		if fd.Before(startDay) {
			startDay = fd
		}
	}
	days := int(today.Sub(startDay)/(24*time.Hour)) + 1
	if days <= 90 {
		starts := make([]time.Time, days)
		for i := range days {
			starts[i] = startDay.AddDate(0, 0, i)
		}
		return "day", starts
	}
	// Align startDay to Monday.
	wd := (int(startDay.Weekday()) + 6) % 7
	weekStart := startDay.AddDate(0, 0, -wd)
	var starts []time.Time
	for !weekStart.After(today) {
		starts = append(starts, weekStart)
		weekStart = weekStart.AddDate(0, 0, 7)
	}
	return "week", starts
}

func formatTrendBucketLabel(unit string, st time.Time, first bool) string {
	if unit != "hour" {
		return st.Format("01-02")
	}
	if st.Hour() == 0 || first {
		return st.Format("01-02 15:00")
	}
	return st.Format("15:00")
}

func trendBucketKey(unit string, tl time.Time, loc *time.Location) time.Time {
	switch unit {
	case "hour":
		return time.Date(tl.Year(), tl.Month(), tl.Day(), tl.Hour(), 0, 0, 0, loc)
	case "week":
		d := time.Date(tl.Year(), tl.Month(), tl.Day(), 0, 0, 0, 0, loc)
		wd := (int(d.Weekday()) + 6) % 7
		return d.AddDate(0, 0, -wd)
	default:
		return time.Date(tl.Year(), tl.Month(), tl.Day(), 0, 0, 0, 0, loc)
	}
}

func incrementTrendPoint(pt *generated.AnalyticsTrendPoint, kind string) {
	switch kind {
	case string(domain.QueueEventMerged), string(domain.QueueEventMergeReconciled):
		pt.Merged++
	case string(domain.QueueEventMergedExternally):
		pt.MergedExternally++
	case string(domain.QueueEventEjected):
		pt.Ejected++
	case string(domain.QueueEventBranchUpdated):
		pt.BranchUpdates++
	case string(domain.QueueEventSupersededMainCICancelled), string(domain.QueueEventQueuedPRCICancelled), string(domain.QueueEventCandidateCICancelled):
		pt.CancelledMainCi++
	case string(domain.QueueEventEnqueued):
		pt.Enqueued++
	}
}

func splitRepoPair(full string) (string, string) {
	if parts := strings.SplitN(strings.TrimSpace(full), "/", 2); len(parts) == 2 {
		return parts[0], parts[1]
	}
	return strings.TrimSpace(full), ""
}

func round1Float32(v float64) float32 {
	return float32(math.Round(v*10) / 10)
}

func avgIntPtr(vals []int) *int {
	if len(vals) == 0 {
		return nil
	}
	sum := 0
	for _, v := range vals {
		sum += v
	}
	avg := int(math.Round(float64(sum) / float64(len(vals))))
	return &avg
}

func p50IntPtr(vals []int) *int {
	if len(vals) == 0 {
		return nil
	}
	cp := append([]int(nil), vals...)
	sort.Ints(cp)
	p50 := cp[(len(cp)-1)/2]
	return &p50
}
