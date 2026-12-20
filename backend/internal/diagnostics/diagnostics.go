// Package diagnostics projects internal failures into bounded, safe operational evidence.
package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"unicode"

	"github.com/GeWuYou/mergerail/internal/diagnosticid"
	sqlite "modernc.org/sqlite"
)

var (
	serviceTokens = regexp.MustCompile(`mrk_[A-Za-z0-9_-]+`)
	bearerTokens  = regexp.MustCompile(`(?i)\bBearer\s+\S+`)
	sensitiveText = regexp.MustCompile(`(?i)(password|passwd|token|cookie|authorization|secret|credential|signature|body|payload|dsn|sql|query|detail)\s*[:=].*`)
	addresses     = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://\S+|\b[^\s@]+@[^\s@]+\b`)
	quotedText    = regexp.MustCompile("\"[^\"]*\"|'[^']*'|`[^`]*`")
)

// SafeText is a secondary scrubber for application-owned operation text.
// Driver and provider errors must be projected through Cause instead.
func SafeText(value string) string {
	value = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, value)
	value = serviceTokens.ReplaceAllString(value, "[redacted]")
	value = bearerTokens.ReplaceAllString(value, "[redacted]")
	value = sensitiveText.ReplaceAllString(value, "[redacted]")
	value = addresses.ReplaceAllString(value, "[address]")
	value = quotedText.ReplaceAllString(value, "[value]")
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) > 500 {
		return string(runes[:500])
	}
	return value
}

// Cause retains bounded classifications and wrapper operations, never raw SQL or provider payloads.
func Cause(err error) []map[string]any {
	result := make([]map[string]any, 0, 4)
	var visit func(error, int)
	visit = func(current error, depth int) {
		if current == nil || depth > 12 || len(result) >= 24 {
			return
		}
		entry := map[string]any{"type": fmt.Sprintf("%T", current)}

		var sqlErr *sqlite.Error
		var address *url.Error
		var file *os.PathError
		var network *net.OpError
		var dns *net.DNSError
		var errno syscall.Errno
		var provider interface {
			error
			ErrorCode() string
		}
		switch {
		case errors.As(current, &sqlErr):
			entry["category"], entry["code"] = "sqlite", sqlErr.Code()
		case errors.As(current, &provider):
			entry["category"], entry["code"] = "provider", safeCode(provider.ErrorCode())
		case errors.As(current, &address):
			entry["operation"] = SafeText(address.Op)
		case errors.As(current, &file):
			entry["operation"] = SafeText(file.Op)
		case errors.As(current, &network):
			entry["operation"], entry["network"] = SafeText(network.Op), SafeText(network.Net)
		case errors.As(current, &dns):
			entry["category"], entry["timeout"], entry["not_found"] = "dns", dns.IsTimeout, dns.IsNotFound
		case errors.As(current, &errno):
			entry["code"], entry["message"] = int(errno), errno.Error()
		default:
			if fmt.Sprintf("%T", current) == "*errors.errorString" {
				entry["message"] = SafeText(current.Error())
			}
		}
		if child := errors.Unwrap(current); child != nil && fmt.Sprintf("%T", current) == "*fmt.wrapError" {
			entry["operation"] = SafeText(strings.TrimSuffix(current.Error(), child.Error()))
		}

		result = append(result, entry)
		if joined, ok := current.(interface{ Unwrap() []error }); ok { //nolint:errorlint // inspects direct multi-error wrapper only
			for _, child := range joined.Unwrap() {
				visit(child, depth+1)
			}
		} else {
			visit(errors.Unwrap(current), depth+1)
		}
	}
	visit(err, 0)
	return result
}

func safeCode(value string) string {
	if len(value) > 64 {
		return "unknown"
	}
	for _, c := range value {
		valid := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
		if !valid {
			return "unknown"
		}
	}
	return value
}

// Category distinguishes cancellation from deadlines and unexpected failures.
func Category(err error) string {
	if err == nil {
		return "unexpected"
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok { //nolint:errorlint // inspects direct multi-error wrapper only
		children := joined.Unwrap()
		if len(children) == 0 {
			return "unexpected"
		}
		category := "canceled"
		for _, child := range children {
			switch Category(child) {
			case "unexpected":
				return "unexpected"
			case "timeout":
				category = "timeout"
			}
		}
		return category
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return "timeout"
	}
	if child := errors.Unwrap(err); child != nil {
		return Category(child)
	}
	return "unexpected"
}

// Stack captures function symbols and line numbers, without runtime arguments or local file paths.
func Stack() []string {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	var result []string
	for {
		frame, more := frames.Next()
		result = append(result, fmt.Sprintf("%s:%d", frame.Function, frame.Line))
		if !more {
			break
		}
	}
	return result
}

// Log records a non-HTTP failure at its owning boundary with bounded diagnostic attributes.
func Log(ctx context.Context, operation string, err error, attrs ...any) {
	level := slog.LevelError
	if Category(err) == "canceled" {
		level = slog.LevelInfo
	}
	id := diagnosticid.FromContext(ctx)
	if id == "" {
		var generationErr error
		id, generationErr = diagnosticid.New()
		if generationErr != nil {
			attrs = append(attrs, "diagnostic_id_unavailable", true)
		}
	}
	if id != "" {
		attrs = append(attrs, "diagnostic_id", id)
	}
	attrs = append(attrs,
		"diagnostic_origin", "backend",
		"operation", SafeText(operation),
		"category", Category(err),
		"causes", Cause(err),
	)
	slog.Log(ctx, level, "operation failed", attrs...)
}

// Summary produces a bounded safe operational summary, not a public HTTP error message.
func Summary(err error) string {
	if err == nil {
		return ""
	}
	if fmt.Sprintf("%T", err) == "*errors.errorString" {
		return SafeText(err.Error())
	}
	return SafeText(fmt.Sprintf("%s: %v", Category(err), Cause(err)))
}
