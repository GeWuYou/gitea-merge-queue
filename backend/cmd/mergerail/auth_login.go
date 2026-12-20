package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/railclient"
)

type authLoginFlags struct {
	baseURL    string
	token      string
	deviceMode bool
	clientName string
	preset     string
	noBrowser  bool
	asJSON     bool
}

func parseAuthLoginFlags(opts globalOpts, args []string, stderr io.Writer) (authLoginFlags, error) {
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
		return authLoginFlags{}, err
	}
	savedCfg, _ := railclient.LoadConfig()
	baseURL := strings.TrimRight(firstNonEmptyCLI(*u, os.Getenv("MERGERAIL_URL"), savedCfg.URL), "/")
	if baseURL == "" {
		return authLoginFlags{}, fmt.Errorf("--url is required (or set MERGERAIL_URL)")
	}
	name := strings.TrimSpace(*clientName)
	if name == "" {
		name = defaultCLIClientName()
	}
	return authLoginFlags{
		baseURL:    baseURL,
		token:      strings.TrimSpace(*tok),
		deviceMode: *deviceMode,
		clientName: name,
		preset:     strings.TrimSpace(*preset),
		noBrowser:  *noBrowser,
		asJSON:     *asJSON,
	}, nil
}

func runAuthLogin(ctx context.Context, opts globalOpts, args []string, stdout, stderr io.Writer) error {
	f, err := parseAuthLoginFlags(opts, args, stderr)
	if err != nil {
		return err
	}
	// Preserve static token login flow when --token is explicitly supplied.
	if f.token != "" {
		return runStaticTokenLogin(ctx, f.baseURL, f.token, f.asJSON, stdout)
	}

	verifier, challenge, err := generatePKCEPair()
	if err != nil {
		return fmt.Errorf("generate PKCE verifier: %w", err)
	}

	cli := railclient.New(f.baseURL, "", nil)
	startReq, ln, err := buildCLIAuthStartRequest(ctx, f, challenge)
	if err != nil {
		return err
	}
	if ln != nil {
		defer func() { _ = ln.Close() }()
	}

	startResp, err := cli.CLIAuthStart(ctx, startReq)
	if err != nil {
		return fmt.Errorf("start CLI authorization against %s: %w", f.baseURL, err)
	}

	promptOut := stdout
	if f.asJSON {
		promptOut = stderr
	}

	var tokenResp generated.CLITokenResponse
	if f.deviceMode {
		tokenResp, err = completeDeviceLogin(ctx, cli, startResp, verifier, f.noBrowser, promptOut)
	} else {
		tokenResp, err = completeLoopbackLogin(ctx, cli, ln, startResp, verifier, f.noBrowser, promptOut)
	}
	if err != nil {
		return err
	}

	return saveAndPrintOAuthLogin(f.baseURL, tokenResp, f.asJSON, stdout)
}

func buildCLIAuthStartRequest(ctx context.Context, f authLoginFlags, challenge string) (generated.CLIAuthStartRequest, net.Listener, error) {
	s256 := generated.S256
	req := generated.CLIAuthStartRequest{
		ClientName:          f.clientName,
		CodeChallenge:       challenge,
		CodeChallengeMethod: &s256,
	}
	if f.preset != "" {
		p := f.preset
		req.RequestedPreset = &p
	}
	if f.deviceMode {
		mode := generated.Device
		req.Mode = &mode
		return req, nil, nil
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return req, nil, fmt.Errorf("bind loopback callback listener: %w (hint: use --device for headless/SSH environments)", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	cbURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	mode := generated.Loopback
	req.Mode = &mode
	req.LoopbackURI = &cbURI
	return req, ln, nil
}

func maybeOpenAuthBrowser(authorizeURL string, noBrowser bool) {
	if noBrowser {
		return
	}
	if safeURL, err := validateBrowserURL(authorizeURL); err == nil {
		_ = browserOpener(safeURL)
	}
}

func completeDeviceLogin(
	ctx context.Context,
	cli *railclient.Client,
	startResp generated.CLIAuthStartResponse,
	verifier string,
	noBrowser bool,
	promptOut io.Writer,
) (generated.CLITokenResponse, error) {
	printLoginPrompt(promptOut, startResp, noBrowser, true)
	maybeOpenAuthBrowser(startResp.AuthorizeURL, noBrowser)
	return pollForCLIToken(ctx, cli, startResp, verifier)
}

func completeLoopbackLogin(
	ctx context.Context,
	cli *railclient.Client,
	ln net.Listener,
	startResp generated.CLIAuthStartResponse,
	verifier string,
	noBrowser bool,
	promptOut io.Writer,
) (generated.CLITokenResponse, error) {
	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	cbServer := startLoopbackCallbackServer(ln, startResp.RequestID, codeCh, errCh)
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = cbServer.Shutdown(shutCtx)
	}()

	printLoginPrompt(promptOut, startResp, noBrowser, false)
	maybeOpenAuthBrowser(startResp.AuthorizeURL, noBrowser)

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
		return generated.CLITokenResponse{}, cbErr
	case <-timer.C:
		return generated.CLITokenResponse{}, fmt.Errorf("CLI authorization timed out after %ds; please retry `mergerail auth login`", startResp.ExpiresIn)
	case <-ctx.Done():
		return generated.CLITokenResponse{}, ctx.Err()
	}

	tokenResp, err := cli.CLIAuthExchange(ctx, generated.CLIAuthExchangeRequest{
		Code:         authCode,
		CodeVerifier: verifier,
	})
	if err != nil {
		return generated.CLITokenResponse{}, fmt.Errorf("exchange authorization code: %w", err)
	}
	return tokenResp, nil
}

func saveAndPrintOAuthLogin(baseURL string, tokenResp generated.CLITokenResponse, asJSON bool, stdout io.Writer) error {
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
	if asJSON {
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
	_, err := fmt.Fprintf(stdout, "Authorized %s via browser OAuth2 (user=%s, role=%s, scopes=%d, session_expires=%s)\n",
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
		if err := sleepWithContext(ctx, interval); err != nil {
			return generated.CLITokenResponse{}, err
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
		tok, done, nextInterval, err := evaluateCLIPollResponse(res, interval)
		if err != nil {
			return generated.CLITokenResponse{}, err
		}
		if done {
			return tok, nil
		}
		interval = nextInterval
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func evaluateCLIPollResponse(
	res generated.CLIAuthPollResponse,
	curInterval time.Duration,
) (generated.CLITokenResponse, bool, time.Duration, error) {
	switch res.Status {
	case generated.CLIAuthPollResponseStatusApproved:
		if res.Token == nil {
			return generated.CLITokenResponse{}, false, curInterval, fmt.Errorf("server approved authorization but omitted token payload")
		}
		return *res.Token, true, curInterval, nil
	case generated.CLIAuthPollResponseStatusAuthorizationPending:
		if res.PollIntervalSec != nil && *res.PollIntervalSec > 0 {
			return generated.CLITokenResponse{}, false, time.Duration(*res.PollIntervalSec) * time.Second, nil
		}
		return generated.CLITokenResponse{}, false, curInterval, nil
	case generated.CLIAuthPollResponseStatusSlowDown:
		if res.PollIntervalSec != nil && *res.PollIntervalSec > 0 {
			return generated.CLITokenResponse{}, false, time.Duration(*res.PollIntervalSec) * time.Second, nil
		}
		return generated.CLITokenResponse{}, false, curInterval + 2*time.Second, nil
	case generated.CLIAuthPollResponseStatusAccessDenied:
		return generated.CLITokenResponse{}, false, curInterval, fmt.Errorf("CLI authorization denied by user")
	case generated.CLIAuthPollResponseStatusExpiredToken:
		return generated.CLITokenResponse{}, false, curInterval, fmt.Errorf("CLI authorization request expired; please retry `mergerail auth login`")
	default:
		return generated.CLITokenResponse{}, false, curInterval, fmt.Errorf("unexpected CLI poll status %q", res.Status)
	}
}
