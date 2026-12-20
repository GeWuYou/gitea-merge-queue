package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

var browserOpener = openBrowser

const cliCallbackSuccessHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>MergeRail CLI Authorized</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: #0f172a; color: #e2e8f0; display: flex; align-items: center; justify-content: center; min-height: 100vh; margin: 0; }
  .card { background: #1e293b; border: 1px solid #334155; border-radius: 12px; padding: 32px; max-width: 440px; text-align: center; box-shadow: 0 20px 50px rgba(0,0,0,0.35); }
  h1 { margin: 0 0 12px; font-size: 20px; color: #f8fafc; }
  p { margin: 0; font-size: 14px; line-height: 1.6; color: #94a3b8; }
</style>
</head>
<body>
  <div class="card">
    <h1>MergeRail CLI Authorized</h1>
    <p>Authentication succeeded. You may close this browser tab and return to your terminal.</p>
  </div>
</body>
</html>`

const cliCallbackErrorHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>MergeRail CLI Authorization Failed</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: #0f172a; color: #e2e8f0; display: flex; align-items: center; justify-content: center; min-height: 100vh; margin: 0; }
  .card { background: #1e293b; border: 1px solid #7f1d1d; border-radius: 12px; padding: 32px; max-width: 440px; text-align: center; }
  h1 { margin: 0 0 12px; font-size: 20px; color: #fca5a5; }
  p { margin: 0; font-size: 14px; line-height: 1.6; color: #cbd5e1; }
</style>
</head>
<body>
  <div class="card">
    <h1>Authorization Failed</h1>
    <p>The callback request could not be verified. Please return to your terminal and retry <code>mergerail auth login</code>.</p>
  </div>
</body>
</html>`

func startLoopbackCallbackServer(ln net.Listener, expectedState string, codeCh chan<- string, errCh chan<- error) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")

		if errParam := strings.TrimSpace(r.URL.Query().Get("error")); errParam != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, cliCallbackErrorHTML)
			select {
			case errCh <- fmt.Errorf("authorization failed: %s", errParam):
			default:
			}
			return
		}
		gotState := strings.TrimSpace(r.URL.Query().Get("state"))
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		if code == "" || subtle.ConstantTimeCompare([]byte(gotState), []byte(expectedState)) != 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, cliCallbackErrorHTML)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, cliCallbackSuccessHTML)
		select {
		case codeCh <- code:
		default:
		}
	})
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			select {
			case errCh <- fmt.Errorf("loopback callback server error: %w", err):
			default:
			}
		}
	}()
	return srv
}

func generatePKCEPair() (verifier, challenge string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func defaultCLIClientName() string {
	host, err := os.Hostname()
	host = strings.TrimSpace(host)
	if err != nil || host == "" {
		return "mergerail CLI"
	}
	name := fmt.Sprintf("mergerail CLI (%s)", host)
	if len(name) > 80 {
		return name[:80]
	}
	return name
}

func firstNonEmptyCLI(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func validateBrowserURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("empty browser URL")
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return "", fmt.Errorf("browser URL contains control character")
		}
	}
	if strings.ContainsAny(trimmed, " \t\"'<>|^;`") {
		return "", fmt.Errorf("browser URL contains disallowed character")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("malformed browser URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported browser URL scheme %q", u.Scheme)
	}
	if u.Opaque != "" || u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("browser URL missing host")
	}
	return u.String(), nil
}

func openBrowser(targetURL string) error {
	safeURL, err := validateBrowserURL(targetURL)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	ctx := context.Background()
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", safeURL) //nolint:gosec // G204: safeURL validated by validateBrowserURL
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", safeURL) //nolint:gosec // G204: safeURL validated by validateBrowserURL
	default:
		if isWSL() {
			if path, err := exec.LookPath("wslview"); err == nil {
				cmd = exec.CommandContext(ctx, path, safeURL) //nolint:gosec // G204: safeURL validated by validateBrowserURL
			} else if path, err := exec.LookPath("cmd.exe"); err == nil {
				cmd = exec.CommandContext(ctx, path, "/c", "start", "", safeURL) //nolint:gosec // G204: safeURL validated by validateBrowserURL
			}
		}
		if cmd == nil {
			cmd = exec.CommandContext(ctx, "xdg-open", safeURL) //nolint:gosec // G204: safeURL validated by validateBrowserURL
		}
	}
	return cmd.Start()
}

func isWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != "" {
		return true
	}
	raw, err := os.ReadFile("/proc/version")
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(raw)), "microsoft")
}
