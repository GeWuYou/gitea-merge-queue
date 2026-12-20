package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"flag"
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

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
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

func runAuthLogin(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("auth login", flag.ContinueOnError)
	fs.SetOutput(stderr)
	u := fs.String("url", opts.URL, "MergeRail server URL")
	tok := fs.String("token", opts.Token, "Static Service API token (mrk_...) or admin token (skips browser flow)")
	deviceMode := fs.Bool("device", false, "Use headless/SSH device polling mode instead of loopback callback")
	clientName := fs.String("name", "", "Client display name shown in browser consent and active sessions")
	preset := fs.String("preset", "", "Optional requested permission preset hint: analyst|operator|tuner")
	noBrowser := fs.Bool("no-browser", false, "Print authorize URL without attempting to open a browser")
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	savedCfg, _ := railclient.LoadConfig()
	baseURL := strings.TrimRight(firstNonEmptyCLI(*u, os.Getenv("MERGERAIL_URL"), savedCfg.URL), "/")
	if baseURL == "" {
		return fmt.Errorf("--url is required (or set MERGERAIL_URL)")
	}

	// Preserve static token login flow when --token is explicitly supplied.
	staticToken := strings.TrimSpace(*tok)
	if staticToken != "" {
		return runStaticTokenLogin(ctx, baseURL, staticToken, *asJSON, stdout)
	}

	verifier, challenge, err := generatePKCEPair()
	if err != nil {
		return fmt.Errorf("generate PKCE verifier: %w", err)
	}

	name := strings.TrimSpace(*clientName)
	if name == "" {
		name = defaultCLIClientName()
	}

	cli := railclient.New(baseURL, "", nil)
	s256 := generated.S256
	startReq := generated.CLIAuthStartRequest{
		ClientName:          name,
		CodeChallenge:       challenge,
		CodeChallengeMethod: &s256,
	}
	if p := strings.TrimSpace(*preset); p != "" {
		startReq.RequestedPreset = &p
	}

	var ln net.Listener
	if *deviceMode {
		mode := generated.Device
		startReq.Mode = &mode
	} else {
		var lc net.ListenConfig
		ln, err = lc.Listen(ctx, "tcp", "127.0.0.1:0")
		if err != nil {
			return fmt.Errorf("bind loopback callback listener: %w (hint: use --device for headless/SSH environments)", err)
		}
		defer func() { _ = ln.Close() }()
		port := ln.Addr().(*net.TCPAddr).Port
		cbURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
		mode := generated.Loopback
		startReq.Mode = &mode
		startReq.LoopbackURI = &cbURI
	}

	startResp, err := cli.CLIAuthStart(ctx, startReq)
	if err != nil {
		return fmt.Errorf("start CLI authorization against %s: %w", baseURL, err)
	}

	promptOut := stdout
	if *asJSON {
		promptOut = stderr
	}

	var tokenResp generated.CLITokenResponse
	if *deviceMode {
		printLoginPrompt(promptOut, startResp, *noBrowser, true)
		if !*noBrowser {
			if safeURL, urlErr := validateBrowserURL(startResp.AuthorizeURL); urlErr == nil {
				_ = browserOpener(safeURL)
			}
		}
		tokenResp, err = pollForCLIToken(ctx, cli, startResp, verifier)
		if err != nil {
			return err
		}
	} else {
		codeCh := make(chan string, 1)
		errCh := make(chan error, 1)
		cbServer := startLoopbackCallbackServer(ln, startResp.RequestID, codeCh, errCh)
		defer func() {
			shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = cbServer.Shutdown(shutCtx)
		}()

		printLoginPrompt(promptOut, startResp, *noBrowser, false)
		if !*noBrowser {
			if safeURL, urlErr := validateBrowserURL(startResp.AuthorizeURL); urlErr == nil {
				_ = browserOpener(safeURL)
			}
		}

		deadline := time.Duration(startResp.ExpiresIn) * time.Second
		if deadline <= 0 {
			deadline = 5 * time.Minute
		}
		timer := time.NewTimer(deadline)
		defer timer.Stop()

		var authCode string
		select {
		case authCode = <-codeCh:
		case cbErr := <-errCh:
			return cbErr
		case <-timer.C:
			return fmt.Errorf("CLI authorization timed out after %ds; please retry `mergerail auth login`", startResp.ExpiresIn)
		case <-ctx.Done():
			return ctx.Err()
		}

		tokenResp, err = cli.CLIAuthExchange(ctx, generated.CLIAuthExchangeRequest{
			Code:         authCode,
			CodeVerifier: verifier,
		})
		if err != nil {
			return fmt.Errorf("exchange authorization code: %w", err)
		}
	}

	expiresAt := time.Now().UTC().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	cfg := railclient.Config{
		URL:             baseURL,
		AuthMode:        railclient.AuthModeOAuthCLI,
		AccessToken:     tokenResp.AccessToken,
		AccessExpiresAt: expiresAt,
		RefreshToken:    tokenResp.RefreshToken,
		Username:        tokenResp.User.Username,
		Role:            string(tokenResp.Role),
		Scopes:          append([]string(nil), tokenResp.Capabilities...),
	}
	if err := railclient.SaveConfig(cfg); err != nil {
		return err
	}

	if *asJSON {
		return writeJSON(stdout, map[string]any{
			"url":                baseURL,
			"auth_mode":          cfg.AuthMode,
			"user":               tokenResp.User,
			"role":               tokenResp.Role,
			"capabilities":       tokenResp.Capabilities,
			"access_expires_at":  expiresAt,
			"refresh_expires_at": tokenResp.RefreshExpiresAt,
		})
	}
	_, err = fmt.Fprintf(stdout, "Authorized %s via browser OAuth2 (user=%s, role=%s, scopes=%d, session_expires=%s)\n",
		baseURL, tokenResp.User.Username, tokenResp.Role, len(tokenResp.Capabilities),
		tokenResp.RefreshExpiresAt.UTC().Format(time.RFC3339))
	return err
}

func runStaticTokenLogin(ctx context.Context, baseURL, token string, asJSON bool, stdout io.Writer) error {
	cli := railclient.New(baseURL, token, nil)
	st, err := cli.AuthStatus(ctx)
	if err != nil {
		return fmt.Errorf("verify credentials against %s: %w", baseURL, err)
	}
	if st.AuthRequired && !st.Authenticated {
		return fmt.Errorf("authentication rejected by %s", baseURL)
	}
	who := "anonymous"
	role := "admin"
	if st.User != nil {
		who = st.User.Username
		role = string(st.User.Role)
	}
	var scopes []string
	if st.Capabilities != nil {
		scopes = append([]string(nil), (*st.Capabilities)...)
	}
	if err := railclient.SaveConfig(railclient.Config{
		URL:      baseURL,
		AuthMode: railclient.AuthModeStaticToken,
		Token:    token,
		Username: who,
		Role:     role,
		Scopes:   scopes,
	}); err != nil {
		return err
	}
	if asJSON {
		return writeJSON(stdout, st)
	}
	_, err = fmt.Fprintf(stdout, "Saved static token credentials for %s (user=%s, role=%s)\n", baseURL, who, role)
	return err
}

func runAuthStatus(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("auth status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", opts.JSONOut, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, _ := railclient.LoadConfig()
	cli, err := makeClient(opts)
	if err != nil {
		return err
	}
	st, err := cli.AuthStatus(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(stdout, st)
	}
	// Reload config after AuthStatus in case auto-refresh rotated access_expires_at.
	if freshCfg, loadErr := railclient.LoadConfig(); loadErr == nil && freshCfg.URL != "" {
		cfg = freshCfg
	}
	who := "(unauthenticated)"
	role := "-"
	if st.User != nil {
		who = st.User.Username
		role = string(st.User.Role)
	}
	if cli.AuthMode() == railclient.AuthModeOAuthCLI && cfg.Role != "" {
		role = cfg.Role
	}
	var scopes []string
	if st.Capabilities != nil {
		scopes = *st.Capabilities
	} else if len(cfg.Scopes) > 0 {
		scopes = cfg.Scopes
	}
	authMode := cli.AuthMode()
	if strings.TrimSpace(opts.Token) != "" || strings.TrimSpace(os.Getenv("MERGERAIL_TOKEN")) != "" {
		authMode = "static_token (override)"
	}
	outf(stdout, "URL: %s\nAuth Mode: %s\nAuthenticated: %v\nUser: %s (role=%s)\n",
		cli.BaseURL(), authMode, st.Authenticated, who, role)
	if len(scopes) > 0 {
		outf(stdout, "Scopes: %s\n", strings.Join(scopes, ", "))
	}
	if cli.AuthMode() == railclient.AuthModeOAuthCLI && !cfg.AccessExpiresAt.IsZero() {
		outf(stdout, "Access Expires: %s\n", cfg.AccessExpiresAt.UTC().Format(time.RFC3339))
	}
	return nil
}

func runAuthLogout(ctx context.Context, opts globalOpts, stdout io.Writer) error {
	if cli, err := makeClient(opts); err == nil {
		logoutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = cli.Logout(logoutCtx)
		cancel()
	}
	if err := railclient.DeleteConfig(); err != nil {
		return err
	}
	_, err := fmt.Fprintln(stdout, "Logged out and removed saved mergerail credentials")
	return err
}

func printLoginPrompt(w io.Writer, start generated.CLIAuthStartResponse, noBrowser, deviceMode bool) {
	if deviceMode {
		outln(w, "Complete CLI authorization in your browser (device mode):")
	} else if noBrowser {
		outln(w, "Open this URL in your browser to authorize MergeRail CLI:")
	} else {
		outln(w, "Opening browser to authorize MergeRail CLI (or open this URL manually):")
	}
	outf(w, "  URL:  %s\n", start.AuthorizeURL)
	outf(w, "  Code: %s\n", start.UserCode)
	outln(w, "Waiting for approval...")
}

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

func pollForCLIToken(
	ctx context.Context,
	cli *railclient.Client,
	start generated.CLIAuthStartResponse,
	verifier string,
) (generated.CLITokenResponse, error) {
	interval := time.Duration(start.PollIntervalSec) * time.Second
	if interval <= 0 {
		interval = 3 * time.Second
	}
	deadlineSec := start.ExpiresIn
	if deadlineSec <= 0 {
		deadlineSec = 300
	}
	deadline := time.Now().Add(time.Duration(deadlineSec) * time.Second)

	for {
		if time.Now().After(deadline) {
			return generated.CLITokenResponse{}, fmt.Errorf("CLI authorization timed out; please retry `mergerail auth login`")
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return generated.CLITokenResponse{}, ctx.Err()
		case <-timer.C:
		}

		res, err := cli.CLIAuthPoll(ctx, generated.CLIAuthPollRequest{
			DeviceCode:   start.DeviceCode,
			CodeVerifier: verifier,
		})
		if err != nil {
			var apiErr *railclient.APIError
			if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusTooManyRequests {
				interval += 2 * time.Second
				continue
			}
			return generated.CLITokenResponse{}, fmt.Errorf("poll CLI authorization: %w", err)
		}
		switch res.Status {
		case generated.CLIAuthPollResponseStatusApproved:
			if res.Token == nil {
				return generated.CLITokenResponse{}, fmt.Errorf("server approved authorization but omitted token payload")
			}
			return *res.Token, nil
		case generated.CLIAuthPollResponseStatusAuthorizationPending:
			if res.PollIntervalSec != nil && *res.PollIntervalSec > 0 {
				interval = time.Duration(*res.PollIntervalSec) * time.Second
			}
		case generated.CLIAuthPollResponseStatusSlowDown:
			if res.PollIntervalSec != nil && *res.PollIntervalSec > 0 {
				interval = time.Duration(*res.PollIntervalSec) * time.Second
			} else {
				interval += 2 * time.Second
			}
		case generated.CLIAuthPollResponseStatusAccessDenied:
			return generated.CLITokenResponse{}, fmt.Errorf("CLI authorization denied by user")
		case generated.CLIAuthPollResponseStatusExpiredToken:
			return generated.CLITokenResponse{}, fmt.Errorf("CLI authorization request expired; please retry `mergerail auth login`")
		default:
			return generated.CLITokenResponse{}, fmt.Errorf("unexpected CLI poll status %q", res.Status)
		}
	}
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
