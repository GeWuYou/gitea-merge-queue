package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
)

// VerifySignature validates HMAC-SHA256 hex signatures from Gitea, Forgejo, and GitHub in constant time.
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

// VerifyGitLabToken validates GitLab's X-Gitlab-Token shared secret header in constant time.
func VerifyGitLabToken(secret, headerToken string) bool {
	if secret == "" {
		return true
	}
	token := strings.TrimSpace(headerToken)
	if token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(secret)) == 1
}
