package domain

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/mail"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// Sentinel errors for notification channel persistence and validation.
var (
	ErrNotificationChannelAlreadyExists = errors.New("notification channel name already exists")
)

// NotificationChannelKind identifies the transport and native payload format of a channel.
type NotificationChannelKind string

// Supported outbound notification channel kinds.
const (
	NotifyKindGenericWebhook NotificationChannelKind = "generic_webhook"
	NotifyKindSlack          NotificationChannelKind = "slack"
	NotifyKindDiscord        NotificationChannelKind = "discord"
	NotifyKindFeishu         NotificationChannelKind = "feishu"
	NotifyKindDingTalk       NotificationChannelKind = "dingtalk"
	NotifyKindTelegram       NotificationChannelKind = "telegram"
	NotifyKindSMTP           NotificationChannelKind = "smtp"
)

// NotificationDeliveryStatus records the final outcome of an outbound notification delivery.
type NotificationDeliveryStatus string

// Supported outbound notification delivery statuses.
const (
	NotifyDeliveryStatusSent    NotificationDeliveryStatus = "sent"
	NotifyDeliveryStatusFailed  NotificationDeliveryStatus = "failed"
	NotifyDeliveryStatusSkipped NotificationDeliveryStatus = "skipped"
)

// AllNotificationChannelKinds returns all supported notification channel kinds.
func AllNotificationChannelKinds() []NotificationChannelKind {
	return []NotificationChannelKind{
		NotifyKindGenericWebhook,
		NotifyKindSlack,
		NotifyKindDiscord,
		NotifyKindFeishu,
		NotifyKindDingTalk,
		NotifyKindTelegram,
		NotifyKindSMTP,
	}
}

// IsValidNotificationChannelKind reports whether kind is a supported channel kind.
func IsValidNotificationChannelKind(kind NotificationChannelKind) bool {
	switch NotificationChannelKind(strings.ToLower(strings.TrimSpace(string(kind)))) {
	case NotifyKindGenericWebhook,
		NotifyKindSlack,
		NotifyKindDiscord,
		NotifyKindFeishu,
		NotifyKindDingTalk,
		NotifyKindTelegram,
		NotifyKindSMTP:
		return true
	default:
		return false
	}
}

// NotificationChannel represents a persisted multi-channel alerting destination.
type NotificationChannel struct {
	ID           string                  `json:"id"`
	Name         string                  `json:"name"`
	Kind         NotificationChannelKind `json:"kind"`
	Enabled      bool                    `json:"enabled"`
	TargetURL    string                  `json:"target_url"`
	Secret       string                  `json:"secret,omitempty"`
	HasSecret    bool                    `json:"has_secret"`
	Config       map[string]any          `json:"config"`
	Events       []string                `json:"events"`
	RepoPatterns []string                `json:"repo_patterns"`
	CreatedAt    time.Time               `json:"created_at"`
	UpdatedAt    time.Time               `json:"updated_at"`
}

// NotificationDelivery records one outbound notification delivery attempt outcome.
type NotificationDelivery struct {
	ID           int64                      `json:"id"`
	ChannelID    string                     `json:"channel_id"`
	ChannelName  string                     `json:"channel_name"`
	ChannelKind  NotificationChannelKind    `json:"channel_kind"`
	Event        string                     `json:"event"`
	RepoFullName string                     `json:"repo_full_name"`
	Status       NotificationDeliveryStatus `json:"status"`
	HTTPStatus   int                        `json:"http_status"`
	Attempts     int                        `json:"attempts"`
	ErrorMessage string                     `json:"error_message"`
	CreatedAt    time.Time                  `json:"created_at"`
}

// NotificationDeliveryFilter filters paginated outbound notification delivery queries.
type NotificationDeliveryFilter struct {
	ChannelID    string
	Event        string
	Status       string
	RepoFullName string
	Since        *time.Time
	Until        *time.Time
	Limit        int
	Offset       int
}

// Clone returns a defensive copy of NotificationChannel.
func (c NotificationChannel) Clone() NotificationChannel {
	cp := c
	if c.Config != nil {
		cp.Config = make(map[string]any, len(c.Config))
		maps.Copy(cp.Config, c.Config)
	} else {
		cp.Config = map[string]any{}
	}
	if c.Events != nil {
		cp.Events = append([]string(nil), c.Events...)
	} else {
		cp.Events = []string{}
	}
	if c.RepoPatterns != nil {
		cp.RepoPatterns = append([]string(nil), c.RepoPatterns...)
	} else {
		cp.RepoPatterns = []string{}
	}
	return cp
}

// Redacted returns a copy with Secret cleared while preserving HasSecret for API reads.
func (c NotificationChannel) Redacted() NotificationChannel {
	cp := c.Clone()
	cp.HasSecret = cp.HasSecret || strings.TrimSpace(cp.Secret) != ""
	cp.Secret = ""
	return cp
}

// Normalized trims string fields, normalizes enum/event casing, and deduplicates slices.
func (c NotificationChannel) Normalized() NotificationChannel {
	out := c.Clone()
	out.ID = strings.TrimSpace(out.ID)
	out.Name = strings.TrimSpace(out.Name)
	out.Kind = NotificationChannelKind(strings.ToLower(strings.TrimSpace(string(out.Kind))))
	out.TargetURL = strings.TrimSpace(out.TargetURL)
	out.Secret = strings.TrimSpace(out.Secret)
	out.HasSecret = out.HasSecret || out.Secret != ""

	seenEvents := make(map[string]struct{}, len(out.Events))
	events := make([]string, 0, len(out.Events))
	for _, ev := range out.Events {
		norm := strings.ToLower(strings.TrimSpace(ev))
		if norm == "" {
			continue
		}
		if _, dup := seenEvents[norm]; dup {
			continue
		}
		seenEvents[norm] = struct{}{}
		events = append(events, norm)
	}
	out.Events = events

	seenPatterns := make(map[string]struct{}, len(out.RepoPatterns))
	patterns := make([]string, 0, len(out.RepoPatterns))
	for _, pat := range out.RepoPatterns {
		trimmed := strings.TrimSpace(pat)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, dup := seenPatterns[key]; dup {
			continue
		}
		seenPatterns[key] = struct{}{}
		patterns = append(patterns, trimmed)
	}
	out.RepoPatterns = patterns
	return out
}

// ValidateNotificationChannel enforces schema, transport, event, and glob-pattern invariants.
func ValidateNotificationChannel(ch NotificationChannel) error {
	norm := ch.Normalized()
	if norm.Name == "" {
		return fmt.Errorf("%w: notification channel name is required", ErrInvalidPolicy)
	}
	if len(norm.Name) > 120 {
		return fmt.Errorf("%w: notification channel name must be at most 120 characters", ErrInvalidPolicy)
	}
	if !IsValidNotificationChannelKind(norm.Kind) {
		return fmt.Errorf("%w: unsupported notification channel kind %q", ErrInvalidPolicy, ch.Kind)
	}
	for _, ev := range norm.Events {
		if !IsValidNotifyEvent(ev) {
			return fmt.Errorf("%w: unsupported notification event %q", ErrInvalidPolicy, ev)
		}
	}
	for _, pat := range norm.RepoPatterns {
		if _, err := path.Match(strings.ToLower(pat), "org/repo"); err != nil {
			return fmt.Errorf("%w: invalid repo_patterns glob %q: %w", ErrInvalidPolicy, pat, err)
		}
	}
	return validateChannelTransport(norm)
}

func validateChannelTransport(norm NotificationChannel) error {
	switch norm.Kind {
	case NotifyKindGenericWebhook, NotifyKindSlack, NotifyKindDiscord, NotifyKindFeishu, NotifyKindDingTalk:
		if norm.TargetURL == "" {
			return fmt.Errorf("%w: target_url is required for %s channel", ErrInvalidPolicy, norm.Kind)
		}
		return validateChannelHTTPURL(norm.TargetURL)
	case NotifyKindTelegram:
		if ExtractTelegramChatID(norm.Config) == "" {
			return fmt.Errorf("%w: telegram channel requires config.chat_id", ErrInvalidPolicy)
		}
		if norm.TargetURL != "" {
			return validateChannelHTTPURL(norm.TargetURL)
		}
		if norm.Secret == "" {
			return fmt.Errorf("%w: telegram channel requires bot token secret or target_url", ErrInvalidPolicy)
		}
		return nil
	case NotifyKindSMTP:
		return validateSMTPChannel(norm)
	default:
		return fmt.Errorf("%w: unsupported notification channel kind %q", ErrInvalidPolicy, norm.Kind)
	}
}

func validateChannelHTTPURL(raw string) error {
	if strings.ContainsAny(raw, " \t\r\n") {
		return fmt.Errorf("%w: target_url must not contain whitespace", ErrInvalidPolicy)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Hostname()) == "" {
		return fmt.Errorf("%w: target_url must be a valid http(s) URL with a non-empty host", ErrInvalidPolicy)
	}
	if u.User != nil {
		return fmt.Errorf("%w: target_url must not contain userinfo", ErrInvalidPolicy)
	}
	return nil
}

func validateSMTPChannel(norm NotificationChannel) error {
	if norm.TargetURL == "" {
		return fmt.Errorf("%w: smtp channel requires target_url as host:port", ErrInvalidPolicy)
	}
	host, portStr, err := net.SplitHostPort(norm.TargetURL)
	if err != nil || strings.TrimSpace(host) == "" {
		return fmt.Errorf("%w: smtp target_url must be host:port", ErrInvalidPolicy)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("%w: smtp target_url port must be between 1 and 65535", ErrInvalidPolicy)
	}
	from := ExtractSMTPFrom(norm.Config)
	if from == "" || strings.ContainsAny(from, "\r\n") {
		return fmt.Errorf("%w: smtp channel requires valid config.from address", ErrInvalidPolicy)
	}
	if _, err := mail.ParseAddress(from); err != nil {
		return fmt.Errorf("%w: invalid smtp config.from address %q", ErrInvalidPolicy, from)
	}
	recipients := ExtractSMTPRecipients(norm.Config)
	if len(recipients) == 0 {
		return fmt.Errorf("%w: smtp channel requires at least one config.to recipient", ErrInvalidPolicy)
	}
	for _, rcpt := range recipients {
		if strings.ContainsAny(rcpt, "\r\n") {
			return fmt.Errorf("%w: invalid smtp recipient", ErrInvalidPolicy)
		}
		if _, err := mail.ParseAddress(rcpt); err != nil {
			return fmt.Errorf("%w: invalid smtp config.to address %q", ErrInvalidPolicy, rcpt)
		}
	}
	return nil
}

// MatchRepoPatterns reports whether repo matches at least one glob pattern.
// An empty pattern slice matches all repositories (including repo-less system events).
func MatchRepoPatterns(patterns []string, repo string) bool {
	if len(patterns) == 0 {
		return true
	}
	normRepo := strings.ToLower(strings.TrimSpace(repo))
	for _, raw := range patterns {
		pat := strings.ToLower(strings.TrimSpace(raw))
		if pat == "" {
			continue
		}
		if pat == "*" || pat == "**" {
			return true
		}
		if normRepo == "" {
			continue
		}
		if ok, err := path.Match(pat, normRepo); err == nil && ok {
			return true
		}
	}
	return false
}

// ExtractTelegramChatID extracts config.chat_id as a trimmed string (supporting string or numeric JSON values).
func ExtractTelegramChatID(cfg map[string]any) string {
	if cfg == nil {
		return ""
	}
	raw, ok := cfg["chat_id"]
	if !ok || raw == nil {
		return ""
	}
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatInt(int64(v), 10)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

// ExtractSMTPFrom extracts the trimmed config.from address.
func ExtractSMTPFrom(cfg map[string]any) string {
	if cfg == nil {
		return ""
	}
	if v, ok := cfg["from"].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// ExtractSMTPRecipients parses config.to from either a comma-separated string or string/any slice.
func ExtractSMTPRecipients(cfg map[string]any) []string {
	if cfg == nil {
		return nil
	}
	raw, ok := cfg["to"]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case string:
		return appendTrimmedNonEmpty(nil, strings.Split(v, ","))
	case []string:
		return appendTrimmedNonEmpty(nil, v)
	case []any:
		return extractAnyStringSlice(v)
	default:
		return nil
	}
}

func appendTrimmedNonEmpty(out, items []string) []string {
	for _, item := range items {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func extractAnyStringSlice(items []any) []string {
	var out []string
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			continue
		}
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
