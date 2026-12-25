package domain

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// LaneShared is the implicit barrier lane for PRs that touch multiple lanes or unmapped paths.
const LaneShared = "shared"

const (
	maxQueueLanes     = 32
	maxLanePaths      = 64
	maxLaneNameLength = 64
)

var laneNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// QueueLane defines one opt-in monorepo path-glob scheduling lane (configured via [[lanes]] in .mergerail.toml).
type QueueLane struct {
	Name  string   `json:"name" yaml:"name" toml:"name"`
	Paths []string `json:"paths" yaml:"paths" toml:"paths"`
}

// CloneQueueLanes returns a deep copy of lanes.
func CloneQueueLanes(lanes []QueueLane) []QueueLane {
	if len(lanes) == 0 {
		return nil
	}
	out := make([]QueueLane, len(lanes))
	for i, l := range lanes {
		out[i] = QueueLane{
			Name:  l.Name,
			Paths: append([]string(nil), l.Paths...),
		}
	}
	return out
}

// ValidateQueueLanes validates opt-in monorepo lane definitions.
func ValidateQueueLanes(lanes []QueueLane) error {
	if len(lanes) > maxQueueLanes {
		return fmt.Errorf("%w: lanes exceeds maximum %d definitions", ErrInvalidPolicy, maxQueueLanes)
	}
	seen := make(map[string]struct{}, len(lanes))
	for _, lane := range lanes {
		if err := validateQueueLane(lane, seen); err != nil {
			return err
		}
	}
	return nil
}

func validateQueueLane(lane QueueLane, seen map[string]struct{}) error {
	name := strings.ToLower(strings.TrimSpace(lane.Name))
	if name == "" || len(name) > maxLaneNameLength || !laneNameRe.MatchString(name) {
		return fmt.Errorf("%w: invalid lane name %q (must match [a-z0-9][a-z0-9._-]{0,63})", ErrInvalidPolicy, lane.Name)
	}
	if name == LaneShared {
		return fmt.Errorf("%w: lane name %q is reserved for the cross-lane barrier", ErrInvalidPolicy, LaneShared)
	}
	if _, dup := seen[name]; dup {
		return fmt.Errorf("%w: duplicate lane name %q", ErrInvalidPolicy, name)
	}
	seen[name] = struct{}{}
	return validateQueueLanePaths(name, lane.Paths)
}

func validateQueueLanePaths(name string, paths []string) error {
	if len(paths) == 0 {
		return fmt.Errorf("%w: lane %q must define at least one path glob", ErrInvalidPolicy, name)
	}
	if len(paths) > maxLanePaths {
		return fmt.Errorf("%w: lane %q exceeds maximum %d path globs", ErrInvalidPolicy, name, maxLanePaths)
	}
	for _, rawPat := range paths {
		pat := normalizeLanePattern(rawPat)
		if pat == "" {
			return fmt.Errorf("%w: lane %q contains an empty path glob", ErrInvalidPolicy, name)
		}
		if !isValidLaneGlob(pat) {
			return fmt.Errorf("%w: lane %q has invalid path glob %q", ErrInvalidPolicy, name, rawPat)
		}
	}
	return nil
}

// ClassifyPRLane assigns a PR to a single matching lane, LaneShared if files cross lanes
// or touch unmapped paths (or if changedFiles is empty), or "" when no lanes are configured.
func ClassifyPRLane(lanes []QueueLane, changedFiles []string) string {
	if len(lanes) == 0 {
		return ""
	}
	if len(changedFiles) == 0 {
		return LaneShared
	}
	matchedLane := ""
	for _, rawFile := range changedFiles {
		file := normalizeLanePath(rawFile)
		if file == "" {
			continue
		}
		fileLane := ""
		matchCount := 0
		for _, lane := range lanes {
			if laneMatchesFile(lane, file) {
				fileLane = strings.ToLower(strings.TrimSpace(lane.Name))
				matchCount++
			}
		}
		if matchCount != 1 {
			return LaneShared
		}
		if matchedLane == "" {
			matchedLane = fileLane
		} else if matchedLane != fileLane {
			return LaneShared
		}
	}
	if matchedLane == "" {
		return LaneShared
	}
	return matchedLane
}

func laneMatchesFile(lane QueueLane, file string) bool {
	for _, pat := range lane.Paths {
		if MatchLanePath(pat, file) {
			return true
		}
	}
	return false
}

// MatchLanePath matches a slash-separated repository file path against a glob pattern supporting "**".
func MatchLanePath(pattern, filePath string) bool {
	pat := normalizeLanePattern(pattern)
	file := normalizeLanePath(filePath)
	if pat == "" || file == "" {
		return false
	}
	if pat == "**" || pat == "**/*" {
		return true
	}
	patSegs := strings.Split(pat, "/")
	fileSegs := strings.Split(file, "/")
	return matchSegments(patSegs, fileSegs)
}

func matchSegments(patSegs, fileSegs []string) bool {
	for len(patSegs) > 0 {
		seg := patSegs[0]
		if seg == "**" {
			patSegs = patSegs[1:]
			if len(patSegs) == 0 {
				return true
			}
			for i := 0; i <= len(fileSegs); i++ {
				if matchSegments(patSegs, fileSegs[i:]) {
					return true
				}
			}
			return false
		}
		if len(fileSegs) == 0 {
			return false
		}
		ok, err := path.Match(seg, fileSegs[0])
		if err != nil || !ok {
			return false
		}
		patSegs = patSegs[1:]
		fileSegs = fileSegs[1:]
	}
	return len(fileSegs) == 0
}

func normalizeLanePattern(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimPrefix(s, "/")
	return s
}

func normalizeLanePath(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimPrefix(s, "/")
	return s
}

func isValidLaneGlob(pat string) bool {
	for _, seg := range strings.Split(pat, "/") {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, "sample"); err != nil {
			return false
		}
	}
	return true
}
