package domain

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/GeWuYou/mergerail/internal/businessid"
)

// RegistryStatus describes the lifecycle status of a registered identifier or enum value.
type RegistryStatus string

// Lifecycle statuses for registered identifiers and enum values.
const (
	RegistryStatusActive   RegistryStatus = "active"
	RegistryStatusReserved RegistryStatus = "reserved"
	RegistryStatusFrozen   RegistryStatus = "frozen"
)

// RefSpace identifies an internal MergeRail ID namespace rendered as "<PREFIX>-<ID>".
// Prefixes represent ID spaces (table/entity identity), never subtypes.
type RefSpace string

// Registered internal MergeRail reference prefixes.
const (
	RefSpaceCandidate  RefSpace = "B"
	RefSpaceAttempt    RefSpace = "A"
	RefSpaceQueueItem  RefSpace = "Q"
	RefSpaceEvent      RefSpace = "E"
	RefSpaceRollback   RefSpace = "R"
	RefSpacePool       RefSpace = "P"
	RefSpacePolicySnap RefSpace = "S"
)

// CandidateKind classifies the subtype of a candidate (B-<id>) independently of its prefix.
type CandidateKind string

// Registered candidate subtype enum values.
const (
	CandidateKindBatch    CandidateKind = "batch"
	CandidateKindTrain    CandidateKind = "train"
	CandidateKindSingle   CandidateKind = "single"
	CandidateKindBisect   CandidateKind = "bisect"
	CandidateKindPriority CandidateKind = "priority"
	CandidateKindRollback CandidateKind = "rollback"
)

// RefRegistryEntry documents a registered internal reference prefix.
type RefRegistryEntry struct {
	Prefix      RefSpace       `json:"prefix"`
	Entity      string         `json:"entity"`
	Status      RegistryStatus `json:"status"`
	IDSource    string         `json:"id_source"`
	Description string         `json:"description"`
	Example     string         `json:"example"`
}

// CandidateKindEntry documents a registered candidate subtype enum value.
type CandidateKindEntry struct {
	Kind        CandidateKind  `json:"kind"`
	Status      RegistryStatus `json:"status"`
	Description string         `json:"description"`
}

// FrozenIdentifierEntry documents an immutable Forge wire identifier that must never be renamed.
type FrozenIdentifierEntry struct {
	Identifier  string `json:"identifier"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
}

var (
	refPrefixPattern        = regexp.MustCompile(`^[A-Z]{1,3}$`)
	legacyPositiveIntIDExpr = regexp.MustCompile(`^[1-9][0-9]*$`)

	refRegistryEntries = []RefRegistryEntry{
		{
			Prefix:      RefSpaceCandidate,
			Entity:      "candidate",
			Status:      RegistryStatusActive,
			IDSource:    "queue_batches.id",
			Description: "Verification candidate (batch, speculative train slot, or single-PR candidate).",
			Example:     "B-11",
		},
		{
			Prefix:      RefSpaceAttempt,
			Entity:      "attempt",
			Status:      RegistryStatusActive,
			IDSource:    "queue_items.id",
			Description: "Queue merge attempt for a PR entry (used in CLI diagnostics and serial merge trailers).",
			Example:     "A-42",
		},
		{
			Prefix:      RefSpaceQueueItem,
			Entity:      "queue_item",
			Status:      RegistryStatusReserved,
			IDSource:    "queue_items.id",
			Description: "Reserved for direct queue item references.",
			Example:     "Q-1",
		},
		{
			Prefix:      RefSpaceEvent,
			Entity:      "audit_event",
			Status:      RegistryStatusReserved,
			IDSource:    "audit_events.id",
			Description: "Reserved for immutable queue state transition event references.",
			Example:     "E-1",
		},
		{
			Prefix:      RefSpaceRollback,
			Entity:      "rollback",
			Status:      RegistryStatusReserved,
			IDSource:    "future",
			Description: "Reserved for automated rollback operations.",
			Example:     "R-1",
		},
		{
			Prefix:      RefSpacePool,
			Entity:      "runner_pool",
			Status:      RegistryStatusReserved,
			IDSource:    "runner_pools",
			Description: "Reserved for runner pool references.",
			Example:     "P-1",
		},
		{
			Prefix:      RefSpacePolicySnap,
			Entity:      "policy_snapshot",
			Status:      RegistryStatusReserved,
			IDSource:    "global_policy.version",
			Description: "Reserved for policy version snapshot references.",
			Example:     "S-1",
		},
	}

	candidateKindEntries = []CandidateKindEntry{
		{
			Kind:        CandidateKindBatch,
			Status:      RegistryStatusActive,
			Description: "Multi-PR speculative verification batch.",
		},
		{
			Kind:        CandidateKindTrain,
			Status:      RegistryStatusActive,
			Description: "Speculative pipeline train slot built on an unmerged predecessor candidate.",
		},
		{
			Kind:        CandidateKindSingle,
			Status:      RegistryStatusActive,
			Description: "Single-PR verification candidate.",
		},
		{
			Kind:        CandidateKindBisect,
			Status:      RegistryStatusActive,
			Description: "Bisection isolation sub-candidate split from a failing batch.",
		},
		{
			Kind:        CandidateKindPriority,
			Status:      RegistryStatusActive,
			Description: "Expedited priority lane candidate isolating urgent PRs.",
		},
		{
			Kind:        CandidateKindRollback,
			Status:      RegistryStatusReserved,
			Description: "Reserved for automated rollback verification candidates.",
		},
	}

	frozenIdentifierEntries = []FrozenIdentifierEntry{
		{
			Identifier:  "mq-batch-",
			Kind:        "branch_prefix",
			Description: "Ephemeral candidate branch prefix; recovery logic and downstream CI filters depend on it.",
		},
		{
			Identifier:  "mq:batch",
			Kind:        "label",
			Description: "Internal candidate PR label; webhook and scheduler filtering depend on it.",
		},
	}
)

// RefRegistry returns a fresh copy of the authoritative internal reference registry.
func RefRegistry() []RefRegistryEntry {
	out := make([]RefRegistryEntry, len(refRegistryEntries))
	copy(out, refRegistryEntries)
	return out
}

// CandidateKindRegistry returns a fresh copy of the authoritative candidate kind registry.
func CandidateKindRegistry() []CandidateKindEntry {
	out := make([]CandidateKindEntry, len(candidateKindEntries))
	copy(out, candidateKindEntries)
	return out
}

// FrozenIdentifiers returns a fresh copy of the immutable Forge wire identifiers.
func FrozenIdentifiers() []FrozenIdentifierEntry {
	out := make([]FrozenIdentifierEntry, len(frozenIdentifierEntries))
	copy(out, frozenIdentifierEntries)
	return out
}

// LookupRefSpace looks up a registered RefSpace entry.
func LookupRefSpace(space RefSpace) (RefRegistryEntry, bool) {
	for _, entry := range refRegistryEntries {
		if entry.Prefix == space {
			return entry, true
		}
	}
	return RefRegistryEntry{}, false
}

// IsActiveCandidateKind reports whether k is an active CandidateKind in the registry.
func IsActiveCandidateKind(k CandidateKind) bool {
	for _, entry := range candidateKindEntries {
		if entry.Kind == k && entry.Status == RegistryStatusActive {
			return true
		}
	}
	return false
}

// FormatRef formats an internal MergeRail ID under an active RefSpace as "<PREFIX>-<ID>".
// Reserved or unregistered prefixes and invalid IDs are rejected.
func FormatRef(space RefSpace, id string) (string, error) {
	trimmed := strings.TrimSpace(id)
	if !isValidRefID(trimmed) {
		return "", fmt.Errorf("invalid ref id %q: expected UUIDv7 or positive integer", id)
	}
	entry, ok := LookupRefSpace(space)
	if !ok {
		return "", fmt.Errorf("unregistered ref space %q", space)
	}
	if entry.Status != RegistryStatusActive {
		return "", fmt.Errorf("ref space %q is %s and cannot be rendered", space, entry.Status)
	}
	return fmt.Sprintf("%s-%s", entry.Prefix, trimmed), nil
}

// FormatCandidateRef renders a candidate ID using the active B- prefix (e.g. "B-0196...").
func FormatCandidateRef(id string) string {
	trimmed := strings.TrimSpace(id)
	if !isValidRefID(trimmed) {
		return string(RefSpaceCandidate) + "-0"
	}
	return fmt.Sprintf("%s-%s", RefSpaceCandidate, trimmed)
}

// FormatAttemptRef renders a queue attempt ID using the active A- prefix (e.g. "A-0196...").
func FormatAttemptRef(id string) string {
	trimmed := strings.TrimSpace(id)
	if !isValidRefID(trimmed) {
		return string(RefSpaceAttempt) + "-0"
	}
	return fmt.Sprintf("%s-%s", RefSpaceAttempt, trimmed)
}

// ParseRef parses and validates a formatted internal reference such as "B-0196..." or legacy "B-11".
// Reserved or unknown prefixes are rejected.
func ParseRef(raw string) (RefSpace, string, error) {
	trimmed := strings.TrimSpace(raw)
	prefix, idPart, ok := strings.Cut(trimmed, "-")
	if !ok || !refPrefixPattern.MatchString(prefix) {
		return "", "", fmt.Errorf("invalid reference %q: expected <PREFIX>-<ID>", raw)
	}
	space := RefSpace(prefix)
	entry, ok := LookupRefSpace(space)
	if !ok {
		return "", "", fmt.Errorf("unknown reference prefix %q in %q", space, raw)
	}
	if entry.Status != RegistryStatusActive {
		return "", "", fmt.Errorf("reference prefix %q is %s", space, entry.Status)
	}
	if !isValidRefID(idPart) {
		return "", "", fmt.Errorf("invalid id in reference %q", raw)
	}
	return space, idPart, nil
}

func isValidRefID(id string) bool {
	return businessid.Valid(id) || legacyPositiveIntIDExpr.MatchString(id)
}
