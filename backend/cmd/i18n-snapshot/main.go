// Command i18n-snapshot exports deterministic backend presentation identifiers
// for 2-way parity verification against frontend/checks/backend-presentation.json.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
)

type snapshot struct {
	NamingSlots               []string `json:"namingSlots"`
	NamingPresets             []string `json:"namingPresets"`
	NamingVariables           []string `json:"namingVariables"`
	NamingErrorCodes          []string `json:"namingErrorCodes"`
	RefPrefixes               []string `json:"refPrefixes"`
	RegistryStatuses          []string `json:"registryStatuses"`
	CandidateKinds            []string `json:"candidateKinds"`
	FrozenIdentifiers         []string `json:"frozenIdentifiers"`
	FrozenIdentifierKinds     []string `json:"frozenIdentifierKinds"`
	APIErrorCodes             []string `json:"apiErrorCodes"`
	UserSources               []string `json:"userSources"`
	WebhookOutcomes           []string `json:"webhookOutcomes"`
	BatchIncompatibilityCodes []string `json:"batchIncompatibilityCodes"`
	RuntimeMessageKeys        []string `json:"runtimeMessageKeys"`
}

func buildSnapshot() snapshot {
	slots := make([]string, 0)
	for _, s := range domain.AllNamingSlots() {
		slots = append(slots, string(s))
	}

	presets := make([]string, 0)
	for _, p := range domain.NamingPresets() {
		presets = append(presets, p.ID)
	}

	vars := make([]string, 0)
	for _, v := range domain.NamingVariables() {
		vars = append(vars, v.Key)
	}

	refPrefixSet := make(map[string]struct{})
	statusSet := make(map[string]struct{})
	for _, r := range domain.RefRegistry() {
		refPrefixSet[string(r.Prefix)] = struct{}{}
		statusSet[string(r.Status)] = struct{}{}
	}

	candKinds := make([]string, 0)
	for _, k := range domain.CandidateKindRegistry() {
		candKinds = append(candKinds, string(k.Kind))
		statusSet[string(k.Status)] = struct{}{}
	}

	frozenIDs := make([]string, 0)
	frozenKindSet := make(map[string]struct{})
	for _, f := range domain.FrozenIdentifiers() {
		frozenIDs = append(frozenIDs, f.Identifier)
		frozenKindSet[f.Kind] = struct{}{}
	}

	return snapshot{
		NamingSlots:               sortedUnique(slots),
		NamingPresets:             sortedUnique(presets),
		NamingVariables:           sortedUnique(vars),
		NamingErrorCodes:          sortedUnique(domain.AllNamingErrorCodes()),
		RefPrefixes:               sortedKeys(refPrefixSet),
		RegistryStatuses:          sortedKeys(statusSet),
		CandidateKinds:            sortedUnique(candKinds),
		FrozenIdentifiers:         sortedUnique(frozenIDs),
		FrozenIdentifierKinds:     sortedKeys(frozenKindSet),
		APIErrorCodes:             sortedUnique(httpresponse.AllErrorCodes()),
		UserSources:               sortedUnique(domain.AllUserSources()),
		WebhookOutcomes:           sortedUnique(domain.AllWebhookOutcomes()),
		BatchIncompatibilityCodes: sortedUnique(domain.AllBatchIncompatibilityCodes()),
		RuntimeMessageKeys:        sortedUnique(domain.AllRuntimeMessageKeys()),
	}
}

func sortedUnique(in []string) []string {
	set := make(map[string]struct{}, len(in))
	for _, v := range in {
		if v != "" {
			set[v] = struct{}{}
		}
	}
	return sortedKeys(set)
}

func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func marshalSnapshot() ([]byte, error) {
	data, err := json.MarshalIndent(buildSnapshot(), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func main() {
	outPath := flag.String("out", "", "optional output path for backend-presentation.json")
	flag.Parse()

	data, err := marshalSnapshot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "marshal i18n snapshot: %v\n", err)
		os.Exit(1)
	}
	if *outPath != "" {
		if err := os.WriteFile(*outPath, data, 0o644); err != nil { //nolint:gosec // G306: generated committed JSON fixture
			fmt.Fprintf(os.Stderr, "write i18n snapshot: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if _, err := os.Stdout.Write(data); err != nil {
		fmt.Fprintf(os.Stderr, "stdout write i18n snapshot: %v\n", err)
		os.Exit(1)
	}
}
