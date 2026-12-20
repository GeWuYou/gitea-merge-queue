package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GeWuYou/mergerail/internal/api/generated"
)

func TestCLINamingShowPreviewAndSetEmptyBody(t *testing.T) {
	var capturedUpdate generated.UpdateNamingRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/naming/catalog":
			_ = json.NewEncoder(w).Encode(generated.NamingCatalogResponse{
				Scope: generated.NamingCatalogResponseScopeGlobal,
				Effective: []generated.ResolvedNamingSlot{
					{
						Slot:            generated.CandidatePrTitle,
						Template:        "[MergeRail] {kind} {ref} · {members} → {base}",
						DefaultTemplate: "[MergeRail] {kind} {ref} · {members} → {base}",
						Source:          generated.NamingSourceDefault,
					},
				},
				Slots:             []generated.NamingSlotSpec{},
				Variables:         []generated.NamingVariableSpec{},
				Presets:           []generated.NamingPreset{},
				Refs:              []generated.RefRegistryEntry{},
				CandidateKinds:    []generated.CandidateKindEntry{},
				FrozenIdentifiers: []generated.FrozenIdentifierEntry{},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/naming/preview":
			_ = json.NewEncoder(w).Encode(generated.NamingPreviewResponse{
				Valid:        true,
				Slot:         generated.CandidatePrTitle,
				Rendered:     "[MergeRail] batch B-11 · #495, #496 → main",
				SampleSource: generated.BuiltinSample,
				Errors:       []generated.NamingValidationError{},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/naming":
			_ = json.NewDecoder(r.Body).Decode(&capturedUpdate)
			_ = json.NewEncoder(w).Encode(generated.UpdateNamingResponse{
				Applied: true,
				Scope:   generated.UpdateNamingResponseScopeGlobal,
				Changes: []generated.NamingSlotChange{
					{
						Slot:           generated.MergeCommitBody,
						EffectiveAfter: "",
						SourceAfter:    generated.NamingSourceGlobal,
						Preview:        "",
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	opts := globalOpts{URL: srv.URL, Token: "test-token"}
	var stdout, stderr bytes.Buffer

	if err := runNaming(context.Background(), opts, []string{"show", "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("naming show failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "candidate_pr_title") {
		t.Fatalf("unexpected naming show output: %s", stdout.String())
	}

	stdout.Reset()
	if err := runNaming(context.Background(), opts, []string{"preview", "--slot", "candidate_pr_title", "--template", "[MergeRail] {kind} {ref} · {members} → {base}", "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("naming preview failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "B-11") {
		t.Fatalf("unexpected naming preview output: %s", stdout.String())
	}

	// Verify explicitly passing --merge-commit-body "" sends a non-nil pointer to empty string.
	stdout.Reset()
	if err := runNaming(context.Background(), opts, []string{"set", "--scope", "global", "--merge-commit-body", "", "--json"}, &stdout, &stderr); err != nil {
		t.Fatalf("naming set failed: %v", err)
	}
	if capturedUpdate.Templates == nil || capturedUpdate.Templates.MergeCommitBody == nil || *capturedUpdate.Templates.MergeCommitBody != "" {
		t.Fatalf("expected non-nil empty merge_commit_body in request, got %+v", capturedUpdate.Templates)
	}
}
