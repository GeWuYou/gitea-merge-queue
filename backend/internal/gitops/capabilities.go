package gitops

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	"github.com/GeWuYou/mergerail/internal/forge"
)

const (
	defaultPRRefFormat     = "refs/pull/%d/head"
	defaultGitAuthUsername = "x-access-token"
)

// WithForgeCapabilities configures provider-specific PR ref format and Git HTTP auth username.
func (b *ExecBuilder) WithForgeCapabilities(caps forge.Capabilities) *ExecBuilder {
	if b == nil {
		return nil
	}
	if refFmt := strings.TrimSpace(caps.PRRefFormat); refFmt != "" {
		b.prRefFormat = refFmt
	}
	if authUser := strings.TrimSpace(caps.GitAuthUsername); authUser != "" {
		b.gitAuthUsername = authUser
	}
	return b
}

func (b *ExecBuilder) prRef(prNumber int) string {
	refFmt := strings.TrimSpace(b.prRefFormat)
	if refFmt == "" {
		refFmt = defaultPRRefFormat
	}
	return fmt.Sprintf(refFmt, prNumber)
}

func (b *ExecBuilder) authUsername() string {
	user := strings.TrimSpace(b.gitAuthUsername)
	if user == "" {
		return defaultGitAuthUsername
	}
	return user
}

func (b *ExecBuilder) gitBasicAuthHeader() string {
	basic := base64.StdEncoding.EncodeToString([]byte(b.authUsername() + ":" + b.token))
	return "Authorization: Basic " + basic
}

func normalizeGitBaseURL(rawURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	for _, suffix := range []string{"/api/v1", "/api/v3", "/api/v4"} {
		trimmed = strings.TrimSuffix(trimmed, suffix)
	}
	if u, err := url.Parse(trimmed); err == nil && strings.EqualFold(u.Host, "api.github.com") {
		return "https://github.com"
	}
	return trimmed
}
