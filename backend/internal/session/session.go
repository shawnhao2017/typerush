package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/redis/go-redis/v9"
)

var ErrUnauthenticated = errors.New("unauthenticated")

type Player struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

type Manager struct {
	Redis      *redis.Client
	CookieName string
	TTL        time.Duration
	Secure     bool
}

func (m Manager) Create(ctx context.Context, w http.ResponseWriter, player Player) error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("generate session id: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	payload, err := json.Marshal(player)
	if err != nil {
		return fmt.Errorf("marshal session: %w", err)
	}
	if err := m.Redis.Set(ctx, redisKey(token), payload, m.TTL).Err(); err != nil {
		return fmt.Errorf("store session: %w", err)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     m.CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(m.TTL.Seconds()),
		HttpOnly: true,
		Secure:   m.Secure,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

func (m Manager) Get(ctx context.Context, r *http.Request) (Player, error) {
	var player Player
	cookie, err := r.Cookie(m.CookieName)
	if err != nil || cookie.Value == "" {
		return player, ErrUnauthenticated
	}
	payload, err := m.Redis.Get(ctx, redisKey(cookie.Value)).Bytes()
	if errors.Is(err, redis.Nil) {
		return player, ErrUnauthenticated
	}
	if err != nil {
		return player, fmt.Errorf("load session: %w", err)
	}
	if err := json.Unmarshal(payload, &player); err != nil {
		return player, fmt.Errorf("decode session: %w", err)
	}
	if player.ID == "" {
		return player, ErrUnauthenticated
	}
	return player, nil
}

func (m Manager) Delete(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
	if cookie, err := r.Cookie(m.CookieName); err == nil && cookie.Value != "" {
		if err := m.Redis.Del(ctx, redisKey(cookie.Value)).Err(); err != nil {
			return fmt.Errorf("delete session: %w", err)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     m.CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   m.Secure,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

func redisKey(token string) string {
	digest := sha256.Sum256([]byte(token))
	return "auth:session:" + hex.EncodeToString(digest[:])
}
