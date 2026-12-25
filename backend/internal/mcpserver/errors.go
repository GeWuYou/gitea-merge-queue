package mcpserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

type structuredToolError struct {
	Code              string `json:"code"`
	Message           string `json:"message"`
	Retryable         bool   `json:"retryable"`
	MissingCapability string `json:"missing_capability,omitempty"`
	Remediation       string `json:"remediation"`
}

var missingCapRe = regexp.MustCompile(`missing capability ([a-z0-9._-]+)`)

func formatToolError(toolName string, err error) string {
	payload := classifyToolError(toolName, err)
	b, mErr := json.MarshalIndent(payload, "", "  ")
	if mErr != nil {
		return err.Error()
	}
	return string(b)
}

func classifyToolError(toolName string, err error) structuredToolError {
	msg := ""
	if err != nil {
		msg = strings.TrimSpace(err.Error())
	}
	lower := strings.ToLower(msg)
	missingCap := ""
	if m := missingCapRe.FindStringSubmatch(lower); len(m) == 2 {
		missingCap = m[1]
	}

	if strings.HasPrefix(lower, "unknown tool:") {
		return structuredToolError{
			Code:        "unknown_tool",
			Message:     msg,
			Retryable:   false,
			Remediation: "Call tools/list to inspect available MergeRail MCP tools for your granted capabilities.",
		}
	}

	var apiErr *railclient.APIError
	if errors.As(err, &apiErr) {
		return classifyHTTPStatusError(toolName, apiErr.StatusCode, msg, missingCap)
	}

	switch {
	case errors.Is(err, domain.ErrUnauthorized) || strings.Contains(lower, "401 unauthorized"):
		return structuredToolError{
			Code:        "unauthorized",
			Message:     msg,
			Retryable:   false,
			Remediation: "Re-authenticate via `mergerail auth login` or supply a valid non-expired Bearer token.",
		}
	case errors.Is(err, domain.ErrForbidden) || strings.Contains(lower, "403 forbidden") || missingCap != "":
		return buildForbiddenToolError(toolName, msg, missingCap)
	case errors.Is(err, domain.ErrNotFound) || strings.Contains(lower, "404 not found"):
		return structuredToolError{
			Code:        "not_found",
			Message:     msg,
			Retryable:   false,
			Remediation: "Verify the requested resource ID, repository owner/repo, or PR number using the corresponding list tool.",
		}
	case errors.Is(err, domain.ErrVersionConflict) || strings.Contains(lower, "409 conflict"):
		return structuredToolError{
			Code:        "conflict",
			Message:     msg,
			Retryable:   true,
			Remediation: "Re-read the latest resource state and retry the operation once any concurrent modification or state transition settles.",
		}
	case errors.Is(err, domain.ErrInvalidPolicy) ||
		strings.Contains(lower, "400 bad request") ||
		strings.Contains(lower, "expected owner/repo") ||
		strings.Contains(lower, "is required") ||
		strings.Contains(lower, "must be") ||
		strings.Contains(lower, "unsupported action") ||
		strings.Contains(lower, "json:"):
		return structuredToolError{
			Code:        "invalid_argument",
			Message:     msg,
			Retryable:   false,
			Remediation: "Check the tool's inputSchema in tools/list and correct any missing or invalid parameter values.",
		}
	default:
		return structuredToolError{
			Code:        "internal",
			Message:     msg,
			Retryable:   true,
			Remediation: "Retry the call; if the error persists, inspect server health with mq_get_overview or mq_diagnose.",
		}
	}
}

func classifyHTTPStatusError(toolName string, status int, msg, missingCap string) structuredToolError {
	switch status {
	case http.StatusUnauthorized:
		return structuredToolError{
			Code:        "unauthorized",
			Message:     msg,
			Retryable:   false,
			Remediation: "Re-authenticate via `mergerail auth login` or supply a valid non-expired Bearer token.",
		}
	case http.StatusForbidden:
		return buildForbiddenToolError(toolName, msg, missingCap)
	case http.StatusNotFound:
		return structuredToolError{
			Code:        "not_found",
			Message:     msg,
			Retryable:   false,
			Remediation: "Verify the requested resource ID, repository owner/repo, or PR number using the corresponding list tool.",
		}
	case http.StatusConflict:
		return structuredToolError{
			Code:        "conflict",
			Message:     msg,
			Retryable:   true,
			Remediation: "Re-read the latest resource state and retry the operation.",
		}
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return structuredToolError{
			Code:        "invalid_argument",
			Message:     msg,
			Retryable:   false,
			Remediation: "Check the tool's inputSchema in tools/list and fix the request payload.",
		}
	default:
		return structuredToolError{
			Code:        "internal",
			Message:     msg,
			Retryable:   status >= 500 || status == http.StatusTooManyRequests,
			Remediation: "Retry with backoff; inspect server diagnostics with mq_diagnose if the failure persists.",
		}
	}
}

func buildForbiddenToolError(toolName, msg, missingCap string) structuredToolError {
	remediation := "Request a credential with sufficient role/scopes and matching allowed_repos for this operation."
	if missingCap != "" {
		remediation = "Grant the `" + missingCap + "` capability to the caller's role or token scopes before invoking " + toolName + "."
	} else if strings.Contains(strings.ToLower(msg), "repository") {
		remediation = "Use a credential whose `allowed_repos` scope includes the target owner/repo."
	} else if strings.Contains(strings.ToLower(msg), "interactive web session") {
		remediation = "Perform this credential lifecycle operation from an interactive MergeRail web console session."
	}
	return structuredToolError{
		Code:              "forbidden",
		Message:           msg,
		Retryable:         false,
		MissingCapability: missingCap,
		Remediation:       remediation,
	}
}
