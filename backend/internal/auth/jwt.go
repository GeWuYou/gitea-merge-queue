package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GeWuYou/mergerail/internal/businessid"
)

const (
	jwtIssuer    = "mergerail"
	jwtClockSkew = 30 * time.Second
)

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

// AccessClaims are the verified claims carried by a short-lived HS256 Access JWT.
type AccessClaims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"`
	Audience  string `json:"aud,omitempty"`
	Username  string `json:"usr"`
	Role      string `json:"rol"`
	SessionID string `json:"sid,omitempty"`
	IssuedAt  int64  `json:"iat"`
	NotBefore int64  `json:"nbf"`
	ExpiresAt int64  `json:"exp"`
}

// UserID validates and returns the UUIDv7 user ID from Subject.
func (c AccessClaims) UserID() (string, error) {
	if !businessid.Valid(c.Subject) {
		return "", errors.New("invalid jwt subject user id")
	}
	return c.Subject, nil
}

// IssueAccessToken signs a short-lived HS256 JWT using stdlib HMAC-SHA256.
func IssueAccessToken(secret []byte, userID string, username, role, familyID string, now time.Time, ttl time.Duration) (string, error) {
	return IssueAccessTokenWithAudience(secret, userID, username, role, familyID, "", now, ttl)
}

// IssueAccessTokenWithAudience signs a short-lived HS256 JWT optionally bound to an RFC 8707 audience URI.
func IssueAccessTokenWithAudience(secret []byte, userID string, username, role, familyID, audience string, now time.Time, ttl time.Duration) (string, error) {
	if len(secret) < 16 {
		return "", errors.New("jwt signing secret too short")
	}
	hdrJSON, err := json.Marshal(jwtHeader{Alg: "HS256", Typ: "JWT"})
	if err != nil {
		return "", err
	}
	claims := AccessClaims{
		Issuer:    jwtIssuer,
		Subject:   strings.TrimSpace(userID),
		Audience:  strings.TrimSpace(audience),
		Username:  username,
		Role:      role,
		SessionID: familyID,
		IssuedAt:  now.UTC().Unix(),
		NotBefore: now.UTC().Unix(),
		ExpiresAt: now.UTC().Add(ttl).Unix(),
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	sig := computeHS256(secret, signingInput)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// VerifyAccessToken validates signature, algorithm pinning (HS256 only), issuer, expiry, and nbf.
func VerifyAccessToken(secret []byte, token string, now time.Time) (AccessClaims, error) {
	var zero AccessClaims
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return zero, errors.New("malformed jwt")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return zero, errors.New("invalid jwt header encoding")
	}
	var hdr jwtHeader
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return zero, errors.New("invalid jwt header json")
	}
	if hdr.Alg != "HS256" || (hdr.Typ != "" && !strings.EqualFold(hdr.Typ, "JWT")) {
		return zero, fmt.Errorf("unsupported jwt alg %q", hdr.Alg)
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return zero, errors.New("invalid jwt signature encoding")
	}
	expected := computeHS256(secret, parts[0]+"."+parts[1])
	if subtle.ConstantTimeCompare(sigBytes, expected) != 1 {
		return zero, errors.New("invalid jwt signature")
	}

	claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return zero, errors.New("invalid jwt payload encoding")
	}
	var claims AccessClaims
	if err := json.Unmarshal(claimsBytes, &claims); err != nil {
		return zero, errors.New("invalid jwt payload json")
	}
	if claims.Issuer != jwtIssuer {
		return zero, errors.New("invalid jwt issuer")
	}
	nowUnix := now.UTC().Unix()
	skew := int64(jwtClockSkew.Seconds())
	if claims.ExpiresAt <= 0 || nowUnix > claims.ExpiresAt+skew {
		return zero, errors.New("jwt expired")
	}
	if claims.NotBefore > 0 && nowUnix+skew < claims.NotBefore {
		return zero, errors.New("jwt not valid yet")
	}
	if claims.Subject == "" {
		return zero, errors.New("missing jwt subject")
	}
	return claims, nil
}

func computeHS256(secret []byte, signingInput string) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(signingInput))
	return mac.Sum(nil)
}
