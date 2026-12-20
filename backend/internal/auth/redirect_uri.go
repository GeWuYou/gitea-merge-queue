package auth

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/GeWuYou/mergerail/internal/domain"
)

// ValidateLoopbackURI strictly validates an RFC 8252 loopback redirect URI for CLI OAuth2:
// ONLY scheme "http", host "127.0.0.1" or "::1", port 1024..65535, exact path "/callback",
// and empty userinfo, query, and fragment.
func ValidateLoopbackURI(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: loopback_uri is required for loopback mode", domain.ErrInvalidPolicy)
	}
	if strings.ContainsAny(trimmed, " \t\r\n?#") {
		return "", fmt.Errorf("%w: loopback_uri must not contain whitespace, query, or fragment", domain.ErrInvalidPolicy)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: malformed loopback_uri", domain.ErrInvalidPolicy)
	}
	if u.Scheme != "http" {
		return "", fmt.Errorf("%w: loopback_uri scheme must be http", domain.ErrInvalidPolicy)
	}
	if u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: loopback_uri must not include userinfo, query, or fragment", domain.ErrInvalidPolicy)
	}
	if u.Path != "/callback" || u.RawPath != "" {
		return "", fmt.Errorf("%w: loopback_uri path must be /callback", domain.ErrInvalidPolicy)
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return "", fmt.Errorf("%w: loopback_uri must include an explicit port", domain.ErrInvalidPolicy)
	}
	if host != "127.0.0.1" && host != "::1" {
		return "", fmt.Errorf("%w: loopback_uri host must be 127.0.0.1 or ::1", domain.ErrInvalidPolicy)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || strconv.Itoa(port) != portStr || port < 1024 || port > 65535 {
		return "", fmt.Errorf("%w: loopback_uri port must be between 1024 and 65535", domain.ErrInvalidPolicy)
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/callback", nil
}

// ValidateOAuthRedirectURI validates an OAuth 2.1 redirect_uri for remote MCP clients.
// Permits RFC 8252 loopback HTTP (127.0.0.1, localhost, [::1] with explicit port),
// HTTPS with non-empty host, or allowlisted IDE/agent custom schemes.
func ValidateOAuthRedirectURI(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: redirect_uri must not be empty", domain.ErrInvalidPolicy)
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return "", fmt.Errorf("%w: redirect_uri must not contain whitespace", domain.ErrInvalidPolicy)
	}
	if strings.Contains(raw, "#") {
		return "", fmt.Errorf("%w: redirect_uri must not contain a fragment", domain.ErrInvalidPolicy)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: malformed redirect_uri", domain.ErrInvalidPolicy)
	}
	if u.User != nil || u.Fragment != "" {
		return "", fmt.Errorf("%w: redirect_uri must not contain userinfo or fragment", domain.ErrInvalidPolicy)
	}

	switch strings.ToLower(u.Scheme) {
	case "http":
		return validateLoopbackHTTPRedirectURI(u, raw)
	case "https":
		return validateHTTPSRedirectURI(u, raw)
	case "cursor", "vscode", "vscode-insiders", "windsurf", "antigravity", "claude":
		return validateCustomSchemeRedirectURI(u, raw)
	default:
		return "", fmt.Errorf("%w: unsupported redirect_uri scheme %q", domain.ErrInvalidPolicy, u.Scheme)
	}
}

func validateLoopbackHTTPRedirectURI(u *url.URL, raw string) (string, error) {
	if u.Opaque != "" {
		return "", fmt.Errorf("%w: invalid http redirect_uri", domain.ErrInvalidPolicy)
	}
	host, portStr, splitErr := net.SplitHostPort(u.Host)
	if splitErr != nil {
		return "", fmt.Errorf("%w: loopback http redirect_uri must include an explicit port", domain.ErrInvalidPolicy)
	}
	hostLower := strings.ToLower(host)
	if hostLower != "127.0.0.1" && hostLower != "localhost" && hostLower != "::1" {
		return "", fmt.Errorf("%w: http redirect_uri is only allowed for loopback hosts (127.0.0.1, localhost, ::1)", domain.ErrInvalidPolicy)
	}
	if err := validateRedirectPort(portStr, "loopback"); err != nil {
		return "", err
	}
	return raw, nil
}

func validateHTTPSRedirectURI(u *url.URL, raw string) (string, error) {
	if u.Opaque != "" {
		return "", fmt.Errorf("%w: invalid https redirect_uri", domain.ErrInvalidPolicy)
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("%w: https redirect_uri must include a non-empty host", domain.ErrInvalidPolicy)
	}
	if portStr := u.Port(); portStr != "" {
		if err := validateRedirectPort(portStr, "https"); err != nil {
			return "", err
		}
	}
	return raw, nil
}

func validateCustomSchemeRedirectURI(u *url.URL, raw string) (string, error) {
	if u.Host == "" && strings.TrimLeft(u.Path, "/") == "" && strings.TrimSpace(u.Opaque) == "" {
		return "", fmt.Errorf("%w: custom-scheme redirect_uri must include a host or path", domain.ErrInvalidPolicy)
	}
	return raw, nil
}

func validateRedirectPort(portStr, kind string) error {
	port, err := strconv.Atoi(portStr)
	if err != nil || strconv.Itoa(port) != portStr || port < 1 || port > 65535 {
		return fmt.Errorf("%w: %s redirect_uri port must be 1..65535", domain.ErrInvalidPolicy, kind)
	}
	return nil
}
