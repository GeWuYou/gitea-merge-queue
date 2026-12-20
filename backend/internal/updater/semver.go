// Package updater handles upstream release discovery, manifest verification, backups, and self-update dispatch.
package updater

import (
	"strconv"
	"strings"
)

// SemVer represents a parsed semantic version (MAJOR.MINOR.PATCH[-PRERELEASE]).
type SemVer struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
}

// ParseSemVer parses a version string with an optional leading "v".
func ParseSemVer(raw string) (SemVer, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return SemVer{}, false
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = strings.TrimSpace(s[idx+1:])
		s = s[:idx]
		if pre == "" {
			return SemVer{}, false
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return SemVer{}, false
	}
	maj, err1 := parseNonNegInt(parts[0])
	minVal, err2 := parseNonNegInt(parts[1])
	pat, err3 := parseNonNegInt(parts[2])
	if !err1 || !err2 || !err3 {
		return SemVer{}, false
	}
	return SemVer{
		Major:      maj,
		Minor:      minVal,
		Patch:      pat,
		Prerelease: pre,
	}, true
}

func parseNonNegInt(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// String formats the normalized version without a leading "v".
func (v SemVer) String() string {
	base := strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Patch)
	if v.Prerelease != "" {
		return base + "-" + v.Prerelease
	}
	return base
}

// Compare returns -1 if a < b, 0 if a == b, and +1 if a > b.
func Compare(a, b SemVer) int {
	if a.Major != b.Major {
		return cmpInt(a.Major, b.Major)
	}
	if a.Minor != b.Minor {
		return cmpInt(a.Minor, b.Minor)
	}
	if a.Patch != b.Patch {
		return cmpInt(a.Patch, b.Patch)
	}
	if a.Prerelease == b.Prerelease {
		return 0
	}
	if a.Prerelease == "" {
		return 1
	}
	if b.Prerelease == "" {
		return -1
	}
	return comparePrerelease(a.Prerelease, b.Prerelease)
}

func comparePrerelease(a, b string) int {
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	n := len(ap)
	if len(bp) < n {
		n = len(bp)
	}
	for i := 0; i < n; i++ {
		if ap[i] == bp[i] {
			continue
		}
		ai, aNum := parseNonNegInt(ap[i])
		bi, bNum := parseNonNegInt(bp[i])
		switch {
		case aNum && bNum:
			return cmpInt(ai, bi)
		case aNum:
			return -1
		case bNum:
			return 1
		case ap[i] < bp[i]:
			return -1
		default:
			return 1
		}
	}
	return cmpInt(len(ap), len(bp))
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// NormalizeVersion strips any leading "v" and returns canonical SemVer if valid, else trimmed raw.
func NormalizeVersion(raw string) string {
	if v, ok := ParseSemVer(raw); ok {
		return v.String()
	}
	return strings.TrimPrefix(strings.TrimSpace(raw), "v")
}

// IsNewer reports whether candidate is strictly newer than current.
// Non-semver current builds (e.g., "dev") always return false to prevent accidental local updates.
func IsNewer(current, candidate string) bool {
	cur, okCur := ParseSemVer(current)
	cand, okCand := ParseSemVer(candidate)
	if !okCur || !okCand {
		return false
	}
	return Compare(cand, cur) > 0
}
