package scheduler

import (
	"regexp"
	"sort"
	"strconv"
)

var dependsLineRe = regexp.MustCompile(`(?im)^\s*depends-on\s*:\s*(.+)$`)
var prRefRe = regexp.MustCompile(`#(\d+)`)

// ParseDependsOn extracts unique, sorted pull request numbers referenced via "Depends-On: #123".
func ParseDependsOn(body string, selfPR int) []int {
	if body == "" {
		return nil
	}
	seen := make(map[int]struct{})
	for _, m := range dependsLineRe.FindAllStringSubmatch(body, -1) {
		if len(m) < 2 {
			continue
		}
		for _, ref := range prRefRe.FindAllStringSubmatch(m[1], -1) {
			if len(ref) < 2 {
				continue
			}
			n, err := strconv.Atoi(ref[1])
			if err != nil || n <= 0 || n == selfPR {
				continue
			}
			seen[n] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]int, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}
