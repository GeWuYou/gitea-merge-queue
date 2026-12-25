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
	maxActionJobLogTotalReadBytes = 4 << 20
	maxActionJobLogReadBytes      = 256 << 10
	maxActionJobLogLines          = 40
	maxActionJobLogBytes          = 3072
)

var (
	ansiCSIRegex    = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	ansiOSCRegex    = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	leadingTimeRe   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})\s+`)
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

	raw, err := readBoundedLogTail(resp.Body, maxActionJobLogTotalReadBytes, maxActionJobLogReadBytes)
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

// readBoundedLogTail drains up to maxTotal bytes while retaining at most the last maxTail bytes in memory.
func readBoundedLogTail(r io.Reader, maxTotal, maxTail int) ([]byte, error) {
	if maxTail <= 0 {
		return nil, nil
	}
	limited := io.LimitReader(r, int64(maxTotal))
	buf := make([]byte, 0, min(maxTail, 32<<10))
	chunk := make([]byte, 32<<10)
	for {
		n, err := limited.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			if len(buf) > maxTail*2 {
				copy(buf, buf[len(buf)-maxTail:])
				buf = buf[:maxTail]
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if len(buf) > maxTail {
		buf = buf[len(buf)-maxTail:]
	}
	return buf, nil
}

func sanitizeActionJobLogTail(raw string) string {
	clean := ansiOSCRegex.ReplaceAllString(raw, "")
	clean = ansiCSIRegex.ReplaceAllString(clean, "")
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")

	lines := strings.Split(clean, "\n")
	nonEmpty := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if strings.TrimSpace(trimmed) == "" {
			continue
		}
		nonEmpty = append(nonEmpty, redactLogSecrets(trimmed))
	}
	if len(nonEmpty) == 0 {
		return ""
	}
	cleaned := stripTrailingPostJobLines(nonEmpty)
	if len(cleaned) == 0 {
		cleaned = nonEmpty
	}
	selected := selectFailureLogWindow(cleaned, maxActionJobLogLines)
	joined := strings.Join(selected, "\n")
	return capTailUTF8Bytes(joined, maxActionJobLogBytes)
}

func stripLogTimestamp(line string) string {
	return strings.TrimSpace(leadingTimeRe.ReplaceAllString(strings.TrimSpace(line), ""))
}

func isPostJobBoilerplateStart(body string) bool {
	low := strings.ToLower(body)
	for _, prefix := range []string{
		"run post ",
		"##[group]run post ",
		"post job cleanup",
		"cleaning up container for job",
		"run actions/upload-artifact",
		"run https://github.com/actions/upload-artifact",
		"##[group]run actions/upload-artifact",
		"##[group]run https://github.com/actions/upload-artifact",
		"with the provided path, there will be",
		"starting artifact upload",
		"file upload process has finished",
		"artifact has been finalized",
	} {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	return false
}

func isTrailingRunnerFooter(body string) bool {
	low := strings.ToLower(body)
	return low == "job failed" ||
		(strings.HasPrefix(low, "job '") && strings.HasSuffix(low, "' failed")) ||
		strings.HasPrefix(low, "cleaning up container for job")
}

// stripTrailingPostJobLines drops trailing artifact-upload and post-checkout cleanup sections
// so failure diagnostics retain the failing build/test step instead of runner teardown output.
func stripTrailingPostJobLines(lines []string) []string {
	end := len(lines)
	for end > 0 && isTrailingRunnerFooter(stripLogTimestamp(lines[end-1])) {
		end--
	}
	cut := end
	// Repeatedly strip trailing cleanup/artifact sections (e.g. Post Checkout preceded by upload-artifact).
	for {
		found := -1
		for i := cut - 1; i >= 0; i-- {
			body := stripLogTimestamp(lines[i])
			if isPostJobBoilerplateStart(body) {
				found = i
				break
			}
			// Stop scanning backwards once we hit an unrelated step boundary or real error anchor.
			if isFailureAnchorLine(body) {
				break
			}
		}
		if found <= 0 {
			break
		}
		// Include an immediately preceding "Run Preserve..." / "##[group]Run ..." wrapper if it is an artifact step.
		if found > 0 {
			prevLow := strings.ToLower(stripLogTimestamp(lines[found-1]))
			if strings.Contains(prevLow, "upload-artifact") || strings.Contains(prevLow, "preserve tests and diagnostics") {
				found--
			}
		}
		cut = found
	}
	if cut == 0 {
		return lines
	}
	return lines[:cut]
}

func isFailureAnchorLine(body string) bool {
	low := strings.ToLower(body)
	for _, needle := range []string{
		"##[error]",
		"process completed with exit code",
		"--- fail:",
		"fail:",
		"failed!",
		"assertionerror",
		"error cs",
		"traceback (most recent call last)",
		"panic:",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	if strings.HasPrefix(low, "error:") || strings.HasPrefix(low, "fatal:") || strings.Contains(low, "exit code ") {
		return true
	}
	return false
}

func selectFailureLogWindow(lines []string, maxLines int) []string {
	if len(lines) <= maxLines {
		return lines
	}
	anchor := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if isFailureAnchorLine(stripLogTimestamp(lines[i])) {
			anchor = i
			break
		}
	}
	if anchor < 0 {
		return lines[len(lines)-maxLines:]
	}
	end := min(len(lines), anchor+10)
	start := max(0, end-maxLines)
	return lines[start:end]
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
