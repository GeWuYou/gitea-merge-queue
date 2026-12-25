package domain

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	maxFreezeWindows   = 32
	maxFreezeNameLen   = 128
	maxFreezeReasonLen = 256
)

// FreezeWindow defines a recurring UTC maintenance window or ad-hoc one-shot merge freeze.
type FreezeWindow struct {
	Name              string     `json:"name" yaml:"name" toml:"name"`
	DaysOfWeek        []int      `json:"days_of_week,omitempty" yaml:"days_of_week,omitempty" toml:"days_of_week,omitempty"` // 0=Sun..6=Sat UTC
	StartUTC          string     `json:"start_utc,omitempty" yaml:"start_utc,omitempty" toml:"start_utc,omitempty"`          // "HH:MM"
	EndUTC            string     `json:"end_utc,omitempty" yaml:"end_utc,omitempty" toml:"end_utc,omitempty"`                // "HH:MM" (supports midnight wrap e.g. 22:00..06:00)
	Until             *time.Time `json:"until,omitempty" yaml:"until,omitempty" toml:"until,omitempty"`                      // ad-hoc one-shot freeze until timestamp
	Reason            string     `json:"reason,omitempty" yaml:"reason,omitempty" toml:"reason,omitempty"`
	AllowUrgentBypass bool       `json:"allow_urgent_bypass,omitempty" yaml:"allow_urgent_bypass,omitempty" toml:"allow_urgent_bypass,omitempty"`
}

// ValidateFreezeWindows validates a list of merge freeze / maintenance windows.
func ValidateFreezeWindows(windows []FreezeWindow) error {
	if len(windows) > maxFreezeWindows {
		return fmt.Errorf("%w: freeze_windows exceeds maximum %d entries", ErrInvalidPolicy, maxFreezeWindows)
	}
	for i, w := range windows {
		if err := validateFreezeWindow(i, w); err != nil {
			return err
		}
	}
	return nil
}

func validateFreezeWindow(idx int, w FreezeWindow) error {
	name := strings.TrimSpace(w.Name)
	if name == "" {
		return fmt.Errorf("%w: freeze_windows[%d].name is required", ErrInvalidPolicy, idx)
	}
	if len(name) > maxFreezeNameLen {
		return fmt.Errorf("%w: freeze_windows[%d].name exceeds %d characters", ErrInvalidPolicy, idx, maxFreezeNameLen)
	}
	if len(strings.TrimSpace(w.Reason)) > maxFreezeReasonLen {
		return fmt.Errorf("%w: freeze_windows[%d].reason exceeds %d characters", ErrInvalidPolicy, idx, maxFreezeReasonLen)
	}

	hasStart := strings.TrimSpace(w.StartUTC) != ""
	hasEnd := strings.TrimSpace(w.EndUTC) != ""
	hasUntil := w.Until != nil && !w.Until.IsZero()

	if hasStart != hasEnd {
		return fmt.Errorf("%w: freeze_windows[%d] (%q) must specify both start_utc and end_utc", ErrInvalidPolicy, idx, name)
	}
	if len(w.DaysOfWeek) > 0 && !hasStart {
		return fmt.Errorf("%w: freeze_windows[%d] (%q) sets days_of_week without start_utc/end_utc", ErrInvalidPolicy, idx, name)
	}
	if !hasStart && !hasUntil {
		return fmt.Errorf("%w: freeze_windows[%d] (%q) must specify either recurring start_utc/end_utc or until", ErrInvalidPolicy, idx, name)
	}
	if hasStart {
		startMin, ok := parseFreezeHHMM(w.StartUTC)
		if !ok {
			return fmt.Errorf("%w: freeze_windows[%d] (%q) has invalid start_utc %q (expected HH:MM)", ErrInvalidPolicy, idx, name, w.StartUTC)
		}
		endMin, ok := parseFreezeHHMM(w.EndUTC)
		if !ok {
			return fmt.Errorf("%w: freeze_windows[%d] (%q) has invalid end_utc %q (expected HH:MM)", ErrInvalidPolicy, idx, name, w.EndUTC)
		}
		if startMin == endMin {
			return fmt.Errorf("%w: freeze_windows[%d] (%q) start_utc and end_utc must differ", ErrInvalidPolicy, idx, name)
		}
	}
	for _, day := range w.DaysOfWeek {
		if day < 0 || day > 6 {
			return fmt.Errorf("%w: freeze_windows[%d] (%q) has invalid day_of_week %d (expected 0..6)", ErrInvalidPolicy, idx, name, day)
		}
	}
	return nil
}

// ActiveFreezeWindow returns the active merge freeze window at now, if any.
// When multiple freeze windows overlap, a window that blocks urgent bypass takes precedence.
func (p GlobalPolicy) ActiveFreezeWindow(now time.Time) (*FreezeWindow, bool) {
	var fallback *FreezeWindow
	for i := range p.FreezeWindows {
		w := p.FreezeWindows[i]
		if !w.IsActive(now) {
			continue
		}
		cp := cloneFreezeWindow(w)
		if !cp.AllowUrgentBypass {
			return &cp, true
		}
		if fallback == nil {
			fallback = &cp
		}
	}
	if fallback != nil {
		return fallback, true
	}
	return nil, false
}

// FreezeEndsAt returns the latest end time among all freeze windows active at now.
func (p GlobalPolicy) FreezeEndsAt(now time.Time) (time.Time, bool) {
	var latest time.Time
	for i := range p.FreezeWindows {
		endAt, ok := p.FreezeWindows[i].EndsAt(now)
		if !ok {
			continue
		}
		if latest.IsZero() || endAt.After(latest) {
			latest = endAt
		}
	}
	return latest, !latest.IsZero()
}

// IsActive reports whether this freeze window is active at now (evaluated in UTC).
func (w FreezeWindow) IsActive(now time.Time) bool {
	_, active := w.EndsAt(now)
	return active
}

// EndsAt reports whether this freeze window is active at now and returns when the active span ends in UTC.
func (w FreezeWindow) EndsAt(now time.Time) (time.Time, bool) {
	utc := now.UTC()
	var endAt time.Time
	active := false

	if w.Until != nil && !w.Until.IsZero() {
		untilUTC := w.Until.UTC()
		if utc.Before(untilUTC) {
			endAt = untilUTC
			active = true
		}
	}
	if recEnd, recActive := w.recurringEndsAt(utc); recActive {
		if !active || recEnd.After(endAt) {
			endAt = recEnd
		}
		active = true
	}
	return endAt, active
}

func (w FreezeWindow) recurringEndsAt(utc time.Time) (time.Time, bool) {
	startMin, okStart := parseFreezeHHMM(w.StartUTC)
	endMin, okEnd := parseFreezeHHMM(w.EndUTC)
	if !okStart || !okEnd || startMin == endMin {
		return time.Time{}, false
	}
	nowMin := utc.Hour()*60 + utc.Minute()
	weekday := int(utc.Weekday())
	endH, endM := endMin/60, endMin%60

	if startMin < endMin {
		if !matchesFreezeDay(w.DaysOfWeek, weekday) {
			return time.Time{}, false
		}
		if nowMin < startMin || nowMin >= endMin {
			return time.Time{}, false
		}
		return time.Date(utc.Year(), utc.Month(), utc.Day(), endH, endM, 0, 0, time.UTC), true
	}

	// Midnight wrap-around (e.g., 22:00..06:00).
	if nowMin >= startMin {
		if !matchesFreezeDay(w.DaysOfWeek, weekday) {
			return time.Time{}, false
		}
		nextDay := utc.AddDate(0, 0, 1)
		return time.Date(nextDay.Year(), nextDay.Month(), nextDay.Day(), endH, endM, 0, 0, time.UTC), true
	}
	if nowMin < endMin {
		prevWeekday := (weekday + 6) % 7
		if !matchesFreezeDay(w.DaysOfWeek, prevWeekday) {
			return time.Time{}, false
		}
		return time.Date(utc.Year(), utc.Month(), utc.Day(), endH, endM, 0, 0, time.UTC), true
	}
	return time.Time{}, false
}

func matchesFreezeDay(days []int, weekday int) bool {
	if len(days) == 0 {
		return true
	}
	for _, d := range days {
		if d == weekday {
			return true
		}
	}
	return false
}

func parseFreezeHHMM(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	h, errH := strconv.Atoi(s[:2])
	m, errM := strconv.Atoi(s[3:])
	if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func cloneFreezeWindow(w FreezeWindow) FreezeWindow {
	cp := w
	if len(w.DaysOfWeek) > 0 {
		cp.DaysOfWeek = append([]int(nil), w.DaysOfWeek...)
	}
	if w.Until != nil {
		u := w.Until.UTC()
		cp.Until = &u
	}
	return cp
}

func cloneFreezeWindows(src []FreezeWindow) []FreezeWindow {
	if len(src) == 0 {
		return nil
	}
	out := make([]FreezeWindow, len(src))
	for i, w := range src {
		out[i] = cloneFreezeWindow(w)
	}
	return out
}
