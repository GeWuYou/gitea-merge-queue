package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// VerifySignature validates Gitea's X-Gitea-Signature HMAC-SHA256 hex digest in constant time.
func VerifySignature(secret string, payload []byte, headerSig string) bool {
	if secret == "" {
		return true
	}
	sig := strings.TrimSpace(headerSig)
	sig = strings.TrimPrefix(sig, "sha256=")
	if sig == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(strings.ToLower(sig)), []byte(expected))
}
