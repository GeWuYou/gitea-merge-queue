// Package domain defines core MergeRail models, policies, naming templates, and domain errors.
package domain

import "time"

// CIObservation is scheduler evidence for a particular head and target base.
type CIObservation struct {
	Reason        string            `json:"reason"`
	HeadSHA       string            `json:"head_sha"`
	BaseSHA       string            `json:"base_sha"`
	Summary       string            `json:"summary,omitempty"`
	SummaryKey    string            `json:"summary_key,omitempty"`
	SummaryParams map[string]string `json:"summary_params,omitempty"`
	URL           string            `json:"url,omitempty"`
	Since         time.Time         `json:"since"`
	ObservedAt    time.Time         `json:"observed_at"`
}
