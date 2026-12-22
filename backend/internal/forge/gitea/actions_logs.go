package gitea

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/GeWuYou/mergerail/internal/domain"
	"github.com/GeWuYou/mergerail/internal/forge"
)

const (
	maxActionJobLogReadBytes = 256 << 10
	maxActionJobLogLines     = 40
	maxActionJobLogBytes     = 3072
)

var (
	ansiCSIRegex    = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	ansiOSCRegex    = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	bearerSecretRe  = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
	tokenSecretRe   = regexp.MustCompile(`(?i)\btoken\s+[A-Za-z0-9._~+/=-]{8,}`)
	prefixedTokenRe = regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr|mrk|glpat)_[A-Za-z0-9_-]+`)
	kvSecretRe      = regexp.MustCompile(`(?i)\b(password|secret|api[_-]?key|access[_-]?token)(\s*[:=]\s*)(\S+)`)
)

var _ forge.ActionJobDiagnostics = (*Client)(nil)

// RerunFailedActionJobs triggers a rerun of only failed jobs in a completed Gitea Actions workflow run.
func (c *Client) RerunFailedActionJobs(ctx context.Context, owner, repo string, runID int64) error {
	p := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/rerun-failed-jobs", url.PathEscape(owner), url.PathEscape(repo), runID)
	_, _, err := c.doRaw(ctx, http.MethodPost, p, nil, nil)
	return err
}

// GetActionJobLog fetches a bounded, ANSI-stripped, secret-redacted log tail for a Gitea Actions job.
func (c *Client) GetActionJobLog(ctx context.Context, owner, repo string, jobID int64) (string, error) {
	p := fmt.Sprintf("/repos/%s/%s/actions/jobs/%d/logs", url.PathEscape(owner), url.PathEscape(repo), jobID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+p, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "token "+c.token)
	req.Header.Set("Accept", "text/plain, */*")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("gitea GET %s: %w", p, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxActionJobLogReadBytes))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := extractErrorMessage(raw, resp.Status)
		if resp.StatusCode == http.StatusNotFound {
			return "", fmt.Errorf("%w: %s", domain.ErrNotFound, msg)
		}
		return "", fmt.Errorf("gitea GET %s returned %d: %s", p, resp.StatusCode, msg)
	}
	return sanitizeActionJobLogTail(string(raw)), nil
}

func sanitizeActionJobLogTail(raw string) string {
	clean := ansiOSCRegex.ReplaceAllString(raw, "")
	clean = ansiCSIRegex.ReplaceAllString(clean, "")
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")

	lines := strings.Split(clean, "\n")
	nonEmpty := make([]string, 0, min(len(lines), maxActionJobLogLines))
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if strings.TrimSpace(trimmed) == "" {
			continue
		}
		nonEmpty = append(nonEmpty, redactLogSecrets(trimmed))
	}
	if len(nonEmpty) > maxActionJobLogLines {
		nonEmpty = nonEmpty[len(nonEmpty)-maxActionJobLogLines:]
	}
	joined := strings.Join(nonEmpty, "\n")
	return capTailUTF8Bytes(joined, maxActionJobLogBytes)
}

func redactLogSecrets(line string) string {
	out := bearerSecretRe.ReplaceAllString(line, "Bearer [REDACTED]")
	out = tokenSecretRe.ReplaceAllString(out, "token [REDACTED]")
	out = prefixedTokenRe.ReplaceAllString(out, "${1}_[REDACTED]")
	out = kvSecretRe.ReplaceAllString(out, "${1}${2}[REDACTED]")
	return out
}

func capTailUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}
