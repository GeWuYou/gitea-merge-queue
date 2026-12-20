package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
	"github.com/GeWuYou/mergerail/internal/domain"
)

// CLI/MCP browser authorization lifetimes, polling intervals, and refresh bounds.
const (
	CLIAuthRequestTTL      = 5 * time.Minute
	CLIAuthCodeTTL         = 60 * time.Second
	CLIAuthPollIntervalSec = 3
	DefaultCLIRefreshDays  = 30
	MinCLIRefreshDays      = 1
	MaxCLIRefreshDays      = 365
	userCodeAlphabet       = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // 32 unambiguous chars (no 0/O/1/I)
)

// CLIAuthStartInput captures validated client parameters for starting a CLI/MCP browser authorization.
type CLIAuthStartInput struct {
	ClientName          string
	Mode                string // "loopback" | "device" (defaults to "loopback" when loopback_uri is set, else "device")
	LoopbackURI         string
	CodeChallenge       string
	CodeChallengeMethod string // "" or "S256"
	RequestedPreset     string
	RequestedIP         string
}

// CLIAuthStartResult is returned when a CLI/MCP authorization request is created.
type CLIAuthStartResult struct {
	RequestID       string
	UserCode        string
	DeviceCode      string
	AuthorizeURL    string
	ExpiresInSec    int
	PollIntervalSec int
}

// CLIAuthApproveResult is returned when a signed-in human approves a CLI/MCP authorization request.
type CLIAuthApproveResult struct {
	Mode        string
	CallbackURL string
}

// CLIAuthDenyResult is returned when a signed-in human denies a CLI/MCP authorization request.
type CLIAuthDenyResult struct {
	CallbackURL string
}

// CLIAuthPollResult represents a single device-mode poll outcome.
type CLIAuthPollResult struct {
	Status          string // "approved" | "authorization_pending" | "slow_down" | "access_denied" | "expired_token"
	PollIntervalSec int
	Token           *TokenPair
}

// ComputePKCES256Challenge computes the RFC 7636 S256 code challenge for verifier.
func ComputePKCES256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// VerifyPKCES256 verifies a PKCE S256 code_verifier against a stored code_challenge in constant time.
func VerifyPKCES256(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 || len(challenge) < 43 || len(challenge) > 128 {
		return false
	}
	computed := ComputePKCES256Challenge(verifier)
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

func isValidPKCEChallenge(challenge string) bool {
	if len(challenge) < 43 || len(challenge) > 128 {
		return false
	}
	for i := 0; i < len(challenge); i++ {
		c := challenge[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

// GenerateUserCode generates an unambiguous 8-character human verification code formatted as XXXX-XXXX.
func GenerateUserCode() (string, error) {
	raw, err := randomBytes(8)
	if err != nil {
		return "", err
	}
	buf := make([]byte, 9)
	for i := range 4 {
		buf[i] = userCodeAlphabet[raw[i]&31]
	}
	buf[4] = '-'
	for i := range 4 {
		buf[5+i] = userCodeAlphabet[raw[4+i]&31]
	}
	return string(buf), nil
}

func validateRequestedPreset(preset string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(preset))
	switch p {
	case "", "analyst", "operator", "tuner", "custom":
		return p, nil
	default:
		return "", fmt.Errorf("%w: unsupported requested_preset %q", domain.ErrInvalidPolicy, preset)
	}
}

// AllowCLIStartRate checks per-IP sliding-window rate limit for CLI auth initiation.
func (s *Service) AllowCLIStartRate(ip string) (bool, int) {
	return s.cliStartLimiter.Allow(ip, s.now())
}

// AllowCLIExchangeRate checks per-IP sliding-window rate limit for CLI auth code exchange.
func (s *Service) AllowCLIExchangeRate(ip string) (bool, int) {
	return s.cliExchangeLimiter.Allow(ip, s.now())
}

// AllowCLIPollRate checks per-IP sliding-window rate limit for CLI device polling.
func (s *Service) AllowCLIPollRate(ip string) (bool, int) {
	return s.cliPollLimiter.Allow(ip, s.now())
}

// AllowCLIRefreshRate checks per-IP sliding-window rate limit for CLI token refresh.
func (s *Service) AllowCLIRefreshRate(ip string) (bool, int) {
	return s.cliRefreshLimiter.Allow(ip, s.now())
}

// StartCLIAuth creates a pending CLI/MCP authorization request bound to a PKCE S256 challenge.
func (s *Service) StartCLIAuth(ctx context.Context, in CLIAuthStartInput, r *http.Request) (CLIAuthStartResult, error) {
	clientName := strings.TrimSpace(in.ClientName)
	if clientName == "" || len(clientName) > 80 {
		return CLIAuthStartResult{}, fmt.Errorf("%w: client_name must be 1..80 characters", domain.ErrInvalidPolicy)
	}
	method := strings.TrimSpace(in.CodeChallengeMethod)
	if method != "" && method != "S256" {
		return CLIAuthStartResult{}, fmt.Errorf("%w: code_challenge_method must be S256", domain.ErrInvalidPolicy)
	}
	challenge := strings.TrimSpace(in.CodeChallenge)
	if !isValidPKCEChallenge(challenge) {
		return CLIAuthStartResult{}, fmt.Errorf("%w: invalid PKCE S256 code_challenge", domain.ErrInvalidPolicy)
	}
	preset, err := validateRequestedPreset(in.RequestedPreset)
	if err != nil {
		return CLIAuthStartResult{}, err
	}

	mode, canonicalLoopback, err := resolveCLIAuthMode(in.Mode, in.LoopbackURI)
	if err != nil {
		return CLIAuthStartResult{}, err
	}

	reqID, err := businessid.New()
	if err != nil {
		return CLIAuthStartResult{}, err
	}
	deviceCode, err := randomTokenString(32)
	if err != nil {
		return CLIAuthStartResult{}, err
	}
	userCode, err := GenerateUserCode()
	if err != nil {
		return CLIAuthStartResult{}, err
	}
	now := s.now()
	expiresAt := now.Add(CLIAuthRequestTTL)

	created, err := s.store.CreateCLIAuthRequest(ctx, domain.CLIAuthRequest{
		ID:              reqID,
		UserCode:        userCode,
		DeviceCodeHash:  hashSecret(deviceCode),
		CodeChallenge:   challenge,
		LoopbackURI:     canonicalLoopback,
		ClientName:      clientName,
		RequestedIP:     strings.TrimSpace(in.RequestedIP),
		RequestedPreset: preset,
		Status:          domain.CLIAuthStatusPending,
		ExpiresAt:       expiresAt,
		CreatedAt:       now,
	})
	if err != nil {
		return CLIAuthStartResult{}, err
	}

	respDeviceCode := ""
	if mode == "device" {
		respDeviceCode = deviceCode
	}
	return CLIAuthStartResult{
		RequestID:       created.ID,
		UserCode:        created.UserCode,
		DeviceCode:      respDeviceCode,
		AuthorizeURL:    s.cliAuthorizeURL(r, created.ID),
		ExpiresInSec:    int(CLIAuthRequestTTL.Seconds()),
		PollIntervalSec: CLIAuthPollIntervalSec,
	}, nil
}

func resolveCLIAuthMode(rawMode, loopbackURI string) (string, string, error) {
	mode := strings.ToLower(strings.TrimSpace(rawMode))
	if mode == "" {
		if strings.TrimSpace(loopbackURI) != "" {
			mode = "loopback"
		} else {
			mode = "device"
		}
	}
	switch mode {
	case "loopback":
		canonical, err := ValidateLoopbackURI(loopbackURI)
		return mode, canonical, err
	case "device":
		if strings.TrimSpace(loopbackURI) != "" {
			return "", "", fmt.Errorf("%w: loopback_uri must be empty in device mode", domain.ErrInvalidPolicy)
		}
		return mode, "", nil
	default:
		return "", "", fmt.Errorf("%w: unsupported mode %q", domain.ErrInvalidPolicy, rawMode)
	}
}

func (s *Service) cliAuthorizeURL(r *http.Request, requestID string) string {
	path := "/cli/authorize/" + url.PathEscape(requestID)
	if s.opts.PublicURL != "" {
		return s.opts.PublicURL + path
	}
	if r != nil && r.Host != "" {
		scheme := "http"
		if IsRequestHTTPS(r) {
			scheme = "https"
		}
		return scheme + "://" + r.Host + path
	}
	return path
}

// GetCLIAuthRequest retrieves a CLI authorization request for browser consent display.
func (s *Service) GetCLIAuthRequest(ctx context.Context, id string) (*domain.CLIAuthRequest, error) {
	req, err := s.store.GetCLIAuthRequestByID(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, fmt.Errorf("%w: cli auth request", domain.ErrNotFound)
	}
	if req.Status == domain.CLIAuthStatusPending && s.now().After(req.ExpiresAt) {
		req.Status = domain.CLIAuthStatusExpired
	}
	return req, nil
}
