package domain

import (
	"errors"
	"testing"
	"time"
)

func TestValidateFreezeWindows(t *testing.T) {
	future := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)

	valid := []FreezeWindow{
		{Name: "Nightly", StartUTC: "22:00", EndUTC: "06:00", Reason: "Overnight freeze"},
		{Name: "Friday Release", DaysOfWeek: []int{5}, StartUTC: "16:00", EndUTC: "23:59", AllowUrgentBypass: true},
		{Name: "Incident Hold", Until: &future, Reason: "Prod incident"},
	}
	if err := ValidateFreezeWindows(valid); err != nil {
		t.Fatalf("expected valid freeze windows, got error: %v", err)
	}

	invalidCases := []struct {
		name string
		win  FreezeWindow
	}{
		{name: "empty name", win: FreezeWindow{StartUTC: "10:00", EndUTC: "12:00"}},
		{name: "no schedule or until", win: FreezeWindow{Name: "Empty"}},
		{name: "start without end", win: FreezeWindow{Name: "Half", StartUTC: "10:00"}},
		{name: "end without start", win: FreezeWindow{Name: "Half", EndUTC: "12:00"}},
		{name: "days without times", win: FreezeWindow{Name: "DaysOnly", DaysOfWeek: []int{5}, Until: &future}},
		{name: "bad start format", win: FreezeWindow{Name: "BadStart", StartUTC: "9:00", EndUTC: "12:00"}},
		{name: "hour out of range", win: FreezeWindow{Name: "BadHour", StartUTC: "24:00", EndUTC: "06:00"}},
		{name: "minute out of range", win: FreezeWindow{Name: "BadMin", StartUTC: "10:60", EndUTC: "12:00"}},
		{name: "same start and end", win: FreezeWindow{Name: "ZeroLen", StartUTC: "12:00", EndUTC: "12:00"}},
		{name: "negative day", win: FreezeWindow{Name: "NegDay", DaysOfWeek: []int{-1}, StartUTC: "10:00", EndUTC: "12:00"}},
		{name: "day 7", win: FreezeWindow{Name: "Day7", DaysOfWeek: []int{7}, StartUTC: "10:00", EndUTC: "12:00"}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateFreezeWindows([]FreezeWindow{tc.win})
			if !errors.Is(err, ErrInvalidPolicy) {
				t.Fatalf("expected ErrInvalidPolicy for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestActiveFreezeWindowRecurringWrapAndUntil(t *testing.T) {
	gp := DefaultGlobalPolicy()
	until := time.Date(2026, 12, 26, 15, 30, 0, 0, time.UTC)
	gp.FreezeWindows = []FreezeWindow{
		{
			Name:       "Friday Night Wrap",
			DaysOfWeek: []int{int(time.Friday)},
			StartUTC:   "22:00",
			EndUTC:     "06:00",
			Reason:     "Weekend release freeze",
		},
		{
			Name:              "Hotfix Hold",
			Until:             &until,
			Reason:            "Deploy verification",
			AllowUrgentBypass: true,
		},
	}

	// Friday 2026-12-25 23:00 UTC -> active via Friday Night Wrap, ends Saturday 06:00 UTC.
	friNight := time.Date(2026, 12, 25, 23, 0, 0, 0, time.UTC)
	fw, ok := gp.ActiveFreezeWindow(friNight)
	if !ok || fw.Name != "Friday Night Wrap" || fw.AllowUrgentBypass {
		t.Fatalf("expected Friday Night Wrap to take strict precedence at %v, got %+v (%v)", friNight, fw, ok)
	}
	endAt, ok := fw.EndsAt(friNight)
	wantWrapEnd := time.Date(2026, 12, 26, 6, 0, 0, 0, time.UTC)
	if !ok || !endAt.Equal(wantWrapEnd) {
		t.Fatalf("expected wrap end %v, got %v (%v)", wantWrapEnd, endAt, ok)
	}

	// Saturday 2026-12-26 03:30 UTC -> still inside Friday's overnight wrap!
	satEarly := time.Date(2026, 12, 26, 3, 30, 0, 0, time.UTC)
	fw, ok = gp.ActiveFreezeWindow(satEarly)
	if !ok || fw.Name != "Friday Night Wrap" {
		t.Fatalf("expected Friday Night Wrap active on Saturday 03:30 UTC, got %+v (%v)", fw, ok)
	}

	// Saturday 2026-12-26 06:00 UTC -> Friday wrap ended; Hotfix Hold still active until 15:30 UTC.
	satSix := time.Date(2026, 12, 26, 6, 0, 0, 0, time.UTC)
	fw, ok = gp.ActiveFreezeWindow(satSix)
	if !ok || fw.Name != "Hotfix Hold" || !fw.AllowUrgentBypass {
		t.Fatalf("expected Hotfix Hold at %v, got %+v (%v)", satSix, fw, ok)
	}

	// Saturday 2026-12-26 15:30 UTC -> Hotfix Hold expired, Saturday night not in DaysOfWeek.
	satAfternoon := time.Date(2026, 12, 26, 15, 30, 0, 0, time.UTC)
	if fw, ok := gp.ActiveFreezeWindow(satAfternoon); ok {
		t.Fatalf("expected no active freeze at %v, got %+v", satAfternoon, fw)
	}
	satNight := time.Date(2026, 12, 26, 23, 0, 0, 0, time.UTC)
	if fw, ok := gp.ActiveFreezeWindow(satNight); ok {
		t.Fatalf("expected no active freeze on Saturday night, got %+v", fw)
	}
}

func TestEffectivePolicyMergeApprovalsAndFreezeWindows(t *testing.T) {
	gp := DefaultGlobalPolicy()
	if gp.RequireApprovalsBeforeEnqueue {
		t.Fatal("expected RequireApprovalsBeforeEnqueue default to be false")
	}
	gp.FreezeWindows = []FreezeWindow{{Name: "Global", StartUTC: "01:00", EndUTC: "02:00"}}

	eff := EffectivePolicy{GlobalPolicy: gp}
	tomlReq := true
	eff = eff.ApplyOverride(&RepoOverride{
		RequireApprovalsBeforeEnqueue: &tomlReq,
		FreezeWindows:                 []FreezeWindow{{Name: "TOML", StartUTC: "03:00", EndUTC: "04:00"}},
	})
	if !eff.RequireApprovalsBeforeEnqueue || len(eff.FreezeWindows) != 1 || eff.FreezeWindows[0].Name != "TOML" {
		t.Fatalf("TOML override did not apply cleanly: req=%v windows=%+v", eff.RequireApprovalsBeforeEnqueue, eff.FreezeWindows)
	}

	dbReq := false
	eff = eff.ApplyOverride(&RepoOverride{
		RequireApprovalsBeforeEnqueue: &dbReq,
		FreezeWindows:                 []FreezeWindow{{Name: "DB", StartUTC: "05:00", EndUTC: "06:00"}},
	})
	if eff.RequireApprovalsBeforeEnqueue || len(eff.FreezeWindows) != 1 || eff.FreezeWindows[0].Name != "DB" {
		t.Fatalf("DB override did not supersede TOML: req=%v windows=%+v", eff.RequireApprovalsBeforeEnqueue, eff.FreezeWindows)
	}
}
