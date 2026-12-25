package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

type boolFlagSpec struct {
	name string
	raw  string
	dst  **bool
}

func parseOptionalBools(specs []boolFlagSpec) error {
	for _, s := range specs {
		if err := parseOptionalBool(s.raw, s.dst); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	return nil
}

func setNonEmptyStringPtr(dst **string, src *string) {
	if *src != "" {
		*dst = src
	}
}

func setPositiveIntPtr(dst **int, src *int) {
	if *src > 0 {
		*dst = src
	}
}

func setNonNegativeIntPtr(dst **int, src *int) {
	if *src >= 0 {
		*dst = src
	}
}

func setCSVSlicePtr(dst **[]string, raw string) {
	if raw != "" {
		list := splitCSV(raw)
		*dst = &list
	}
}

func setFreezeWindowsJSONPtr(dst **[]generated.FreezeWindow, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var windows []generated.FreezeWindow
	if err := json.Unmarshal([]byte(trimmed), &windows); err != nil {
		return fmt.Errorf("invalid JSON array: %w", err)
	}
	*dst = &windows
	return nil
}

func setLanesJSONPtr(dst **[]generated.QueueLane, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var lanes []generated.QueueLane
	if err := json.Unmarshal([]byte(trimmed), &lanes); err != nil {
		return fmt.Errorf("invalid JSON array: %w", err)
	}
	*dst = &lanes
	return nil
}

func setAuthorPriorityWeightsPtr(dst **map[string]int, raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := make(map[string]int)
	for _, item := range strings.Split(raw, ",") {
		entry := strings.TrimSpace(item)
		if entry == "" {
			continue
		}
		eq := strings.Index(entry, "=")
		if eq <= 0 {
			return fmt.Errorf("invalid entry %q (expected author=weight)", entry)
		}
		author := strings.TrimSpace(entry[:eq])
		valStr := strings.TrimSpace(entry[eq+1:])
		if author == "" || valStr == "" {
			return fmt.Errorf("invalid entry %q (expected author=weight)", entry)
		}
		val, err := strconv.Atoi(valStr)
		if err != nil {
			return fmt.Errorf("invalid weight for %q: %w", author, err)
		}
		out[author] = val
	}
	*dst = &out
	return nil
}

func parseOptionalBool(raw string, dst **bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return err
	}
	*dst = &v
	return nil
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func boolVal(p *bool) bool {
	if p == nil {
		return false
	}
	return *p
}

func boolValOrDefault(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func intVal(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func strVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func sliceVal(p *[]string) []string {
	if p == nil {
		return []string{}
	}
	return *p
}

func intMapVal(p *map[string]int) map[string]int {
	if p == nil {
		return map[string]int{}
	}
	return *p
}

func lenFreezeWindows(p *[]generated.FreezeWindow) int {
	if p == nil {
		return 0
	}
	return len(*p)
}

func lenLanes(p *[]generated.QueueLane) int {
	if p == nil {
		return 0
	}
	return len(*p)
}
