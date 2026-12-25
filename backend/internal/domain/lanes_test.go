package domain

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestValidateQueueLanes(t *testing.T) {
	t.Run("accepts empty and valid glob definitions", func(t *testing.T) {
		if err := ValidateQueueLanes(nil); err != nil {
			t.Fatalf("nil lanes should be valid: %v", err)
		}
		valid := []QueueLane{
			{Name: "backend", Paths: []string{"backend/**", "services/*/go.mod"}},
			{Name: "frontend-ui", Paths: []string{"frontend/src/**/*.tsx", "frontend/package.json"}},
			{Name: "docs_v1.0", Paths: []string{"docs/**", "*.md"}},
		}
		if err := ValidateQueueLanes(valid); err != nil {
			t.Fatalf("valid lanes rejected: %v", err)
		}
	})

	invalidCases := []struct {
		name  string
		lanes []QueueLane
	}{
		{
			name:  "reserved shared name",
			lanes: []QueueLane{{Name: "shared", Paths: []string{"shared/**"}}},
		},
		{
			name:  "reserved shared name uppercase with spaces",
			lanes: []QueueLane{{Name: " SHARED ", Paths: []string{"shared/**"}}},
		},
		{
			name: "duplicate lane names case-insensitive",
			lanes: []QueueLane{
				{Name: "backend", Paths: []string{"backend/**"}},
				{Name: "Backend", Paths: []string{"api/**"}},
			},
		},
		{
			name:  "empty lane name",
			lanes: []QueueLane{{Name: "   ", Paths: []string{"backend/**"}}},
		},
		{
			name:  "invalid lane name characters",
			lanes: []QueueLane{{Name: "-bad/lane", Paths: []string{"backend/**"}}},
		},
		{
			name:  "lane name too long",
			lanes: []QueueLane{{Name: strings.Repeat("a", maxLaneNameLength+1), Paths: []string{"backend/**"}}},
		},
		{
			name:  "lane without paths",
			lanes: []QueueLane{{Name: "backend", Paths: nil}},
		},
		{
			name:  "lane with empty path glob",
			lanes: []QueueLane{{Name: "backend", Paths: []string{"backend/**", "  "}}},
		},
		{
			name:  "lane with malformed glob bracket",
			lanes: []QueueLane{{Name: "backend", Paths: []string{"backend/[unclosed"}}},
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateQueueLanes(tc.lanes)
			if !errors.Is(err, ErrInvalidPolicy) {
				t.Fatalf("expected ErrInvalidPolicy for %s, got %v", tc.name, err)
			}
		})
	}

	t.Run("rejects excessive lane count", func(t *testing.T) {
		many := make([]QueueLane, maxQueueLanes+1)
		for i := range many {
			many[i] = QueueLane{Name: fmt.Sprintf("lane-%d", i), Paths: []string{fmt.Sprintf("pkg-%d/**", i)}}
		}
		if err := ValidateQueueLanes(many); !errors.Is(err, ErrInvalidPolicy) {
			t.Fatalf("expected ErrInvalidPolicy for %d lanes, got %v", len(many), err)
		}
	})

	t.Run("rejects excessive paths per lane", func(t *testing.T) {
		paths := make([]string, maxLanePaths+1)
		for i := range paths {
			paths[i] = fmt.Sprintf("dir-%d/**", i)
		}
		if err := ValidateQueueLanes([]QueueLane{{Name: "huge", Paths: paths}}); !errors.Is(err, ErrInvalidPolicy) {
			t.Fatalf("expected ErrInvalidPolicy for %d paths, got %v", len(paths), err)
		}
	})
}

func TestMatchLanePath(t *testing.T) {
	cases := []struct {
		pattern string
		file    string
		want    bool
	}{
		{pattern: "**", file: "README.md", want: true},
		{pattern: "**", file: "a/b/c/main.go", want: true},
		{pattern: "**/*", file: "a/b/c.txt", want: true},
		{pattern: "backend/**", file: "backend/main.go", want: true},
		{pattern: "backend/**", file: "backend/internal/api/handler.go", want: true},
		{pattern: "backend/**", file: "backend-extra/main.go", want: false},
		{pattern: "backend/**", file: "frontend/app.tsx", want: false},
		{pattern: "services/**/api/*.go", file: "services/api/server.go", want: true},
		{pattern: "services/**/api/*.go", file: "services/billing/v2/api/handler.go", want: true},
		{pattern: "services/**/api/*.go", file: "services/billing/api/sub/handler.go", want: false},
		{pattern: "*.md", file: "README.md", want: true},
		{pattern: "*.md", file: "docs/README.md", want: false},
		{pattern: "go.mod", file: "./go.mod", want: true},
		{pattern: "backend/**", file: `backend\internal\store\db.go`, want: true},
		{pattern: "", file: "backend/main.go", want: false},
		{pattern: "backend/**", file: "", want: false},
	}

	for _, tc := range cases {
		got := MatchLanePath(tc.pattern, tc.file)
		if got != tc.want {
			t.Errorf("MatchLanePath(%q, %q) = %v, want %v", tc.pattern, tc.file, got, tc.want)
		}
	}
}

func TestClassifyPRLane(t *testing.T) {
	lanes := []QueueLane{
		{Name: "Backend", Paths: []string{"backend/**", "services/api/**"}},
		{Name: "frontend", Paths: []string{"frontend/**"}},
	}

	cases := []struct {
		name  string
		lanes []QueueLane
		files []string
		want  string
	}{
		{
			name:  "empty lanes disables lane classification",
			lanes: nil,
			files: []string{"backend/main.go"},
			want:  "",
		},
		{
			name:  "single lane match normalized lowercase",
			lanes: lanes,
			files: []string{"backend/cmd/server/main.go", "services/api/handler.go"},
			want:  "backend",
		},
		{
			name:  "frontend single lane match",
			lanes: lanes,
			files: []string{"frontend/src/App.tsx"},
			want:  "frontend",
		},
		{
			name:  "multi-lane files fall back to shared barrier",
			lanes: lanes,
			files: []string{"backend/main.go", "frontend/src/App.tsx"},
			want:  LaneShared,
		},
		{
			name:  "unmapped root file falls back to shared barrier",
			lanes: lanes,
			files: []string{"backend/main.go", "Justfile"},
			want:  LaneShared,
		},
		{
			name:  "empty changed files falls back to shared barrier",
			lanes: lanes,
			files: nil,
			want:  LaneShared,
		},
		{
			name:  "blank file entries fall back to shared barrier",
			lanes: lanes,
			files: []string{"  ", ""},
			want:  LaneShared,
		},
		{
			name: "overlapping lane globs fall back to shared barrier",
			lanes: []QueueLane{
				{Name: "all-go", Paths: []string{"**/*.go"}},
				{Name: "backend", Paths: []string{"backend/**"}},
			},
			files: []string{"backend/main.go"},
			want:  LaneShared,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyPRLane(tc.lanes, tc.files)
			if got != tc.want {
				t.Fatalf("ClassifyPRLane() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCloneQueueLanes(t *testing.T) {
	if got := CloneQueueLanes(nil); got != nil {
		t.Fatalf("expected nil clone for empty slice, got %+v", got)
	}
	orig := []QueueLane{{Name: "backend", Paths: []string{"backend/**"}}}
	cloned := CloneQueueLanes(orig)
	cloned[0].Paths[0] = "mutated/**"
	if orig[0].Paths[0] != "backend/**" {
		t.Fatalf("CloneQueueLanes must deep-copy paths, orig mutated to %+v", orig)
	}
}
