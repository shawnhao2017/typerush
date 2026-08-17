package security

import (
	"strings"
	"testing"
	"time"
)

func TestJoinTokenRoundTripAndTamperDetection(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	secret := []byte("0123456789abcdef0123456789abcdef")
	token, err := SignJoinToken(secret, JoinClaims{
		PlayerID:  "player-1",
		MatchID:   "match-1",
		RoomID:    "room-1",
		ShardID:   "shard-1",
		Seat:      1,
		Nonce:     "nonce",
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := VerifyJoinToken(secret, token, now)
	if err != nil {
		t.Fatal(err)
	}
	if claims.PlayerID != "player-1" || claims.RoomID != "room-1" {
		t.Fatalf("unexpected claims: %#v", claims)
	}

	tampered := strings.Replace(token, "a", "b", 1)
	if tampered == token {
		tampered += "x"
	}
	if _, err := VerifyJoinToken(secret, tampered, now); err == nil {
		t.Fatal("expected tampered token to fail")
	}
	if _, err := VerifyJoinToken(secret, token, now.Add(2*time.Minute)); err == nil {
		t.Fatal("expected expired token to fail")
	}
}
