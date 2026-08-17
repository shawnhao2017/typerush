package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var joinTokenHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"TRJ"}`))

type JoinClaims struct {
	PlayerID  string `json:"playerId"`
	MatchID   string `json:"matchId"`
	RoomID    string `json:"roomId"`
	ShardID   string `json:"shardId"`
	Seat      int    `json:"seat"`
	Nonce     string `json:"nonce"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

func SignJoinToken(secret []byte, claims JoinClaims) (string, error) {
	if len(secret) < 32 {
		return "", errors.New("join token secret must be at least 32 bytes")
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("marshal join claims: %w", err)
	}
	encodedPayload := base64.RawURLEncoding.EncodeToString(payload)
	unsigned := joinTokenHeader + "." + encodedPayload
	signature := signHMAC(secret, unsigned)
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func VerifyJoinToken(secret []byte, token string, now time.Time) (JoinClaims, error) {
	var claims JoinClaims
	if len(secret) < 32 {
		return claims, errors.New("join token secret must be at least 32 bytes")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != joinTokenHeader {
		return claims, errors.New("invalid join token format")
	}
	unsigned := parts[0] + "." + parts[1]
	actualSignature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return claims, errors.New("invalid join token signature")
	}
	expectedSignature := signHMAC(secret, unsigned)
	if !hmac.Equal(actualSignature, expectedSignature) {
		return claims, errors.New("invalid join token signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return claims, errors.New("invalid join token payload")
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return claims, errors.New("invalid join token claims")
	}
	if claims.PlayerID == "" || claims.MatchID == "" || claims.RoomID == "" || claims.ShardID == "" || claims.Seat < 1 {
		return claims, errors.New("incomplete join token claims")
	}
	unixNow := now.Unix()
	if claims.ExpiresAt <= unixNow || claims.IssuedAt > unixNow+30 {
		return claims, errors.New("expired or not-yet-valid join token")
	}
	return claims, nil
}

func signHMAC(secret []byte, value string) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(value))
	return mac.Sum(nil)
}
