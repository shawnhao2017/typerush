package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"typerush/backend/internal/config"
	"typerush/backend/internal/httpx"
	"typerush/backend/internal/ids"
	"typerush/backend/internal/infra"
	"typerush/backend/internal/security"
	"typerush/backend/internal/server"
	"typerush/backend/internal/session"
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{3,20}$`)

type app struct {
	db                *pgxpool.Pool
	redis             *redis.Client
	sessions          session.Manager
	passwordParams    security.PasswordParams
	passwordMinLength int
	dummyHash         string
	logger            *slog.Logger
}

type authRequest struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
}

type playerResponse struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Rating      int    `json:"rating"`
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx := context.Background()

	databaseURL, err := config.Required("DATABASE_URL")
	fatalIf(logger, err)
	redisURL, err := config.Required("REDIS_URL")
	fatalIf(logger, err)
	passwordMinLength, err := config.Int("PASSWORD_MIN_LENGTH", 15)
	fatalIf(logger, err)
	sessionTTL, err := config.Duration("SESSION_TTL", 7*24*time.Hour)
	fatalIf(logger, err)
	cookieSecure, err := config.Bool("COOKIE_SECURE", true)
	fatalIf(logger, err)

	db, err := infra.OpenPostgres(ctx, databaseURL)
	fatalIf(logger, err)
	defer db.Close()
	redisClient, err := infra.OpenRedis(ctx, redisURL)
	fatalIf(logger, err)
	defer redisClient.Close()

	params := security.DefaultPasswordParams()
	dummyHash, err := security.HashPassword("this value is used only for constant-time login checks", params)
	fatalIf(logger, err)

	application := &app{
		db:    db,
		redis: redisClient,
		sessions: session.Manager{
			Redis:      redisClient,
			CookieName: config.String("SESSION_COOKIE_NAME", "__Host-session"),
			TTL:        sessionTTL,
			Secure:     cookieSecure,
		},
		passwordParams:    params,
		passwordMinLength: passwordMinLength,
		dummyHash:         dummyHash,
		logger:            logger,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.HealthHandler("platform-api"))
	mux.HandleFunc("GET /readyz", application.ready)
	mux.HandleFunc("POST /v1/auth/register", application.register)
	mux.HandleFunc("POST /v1/auth/login", application.login)
	mux.HandleFunc("POST /v1/auth/logout", application.logout)
	mux.HandleFunc("GET /v1/auth/me", application.me)

	srv := server.New(
		config.String("HTTP_ADDR", ":8080"),
		httpx.Middleware(logger, config.CSV("ALLOWED_ORIGINS"), mux),
		logger,
	)
	runUntilSignal(logger, srv)
}

func (a *app) register(w http.ResponseWriter, r *http.Request) {
	var request authRequest
	if !httpx.DecodeJSON(w, r, &request) {
		return
	}
	request.Username = strings.TrimSpace(request.Username)
	request.DisplayName = strings.TrimSpace(request.DisplayName)
	if !usernamePattern.MatchString(request.Username) {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_username")
		return
	}
	if len(request.Password) < a.passwordMinLength || len(request.Password) > 128 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_password")
		return
	}
	if request.DisplayName == "" {
		request.DisplayName = request.Username
	}
	if utf8.RuneCountInString(request.DisplayName) > 32 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_display_name")
		return
	}

	passwordHash, err := security.HashPassword(request.Password, a.passwordParams)
	if err != nil {
		a.logger.Error("hash password", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	playerID, err := ids.New("p")
	if err != nil {
		a.logger.Error("generate player id", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	normalized := strings.ToLower(request.Username)
	_, err = a.db.Exec(r.Context(), `
		INSERT INTO players(id, username, username_normalized, password_hash, display_name)
		VALUES($1, $2, $3, $4, $5)
	`, playerID, request.Username, normalized, passwordHash, request.DisplayName)
	if err != nil {
		var postgresError *pgconn.PgError
		if errors.As(err, &postgresError) && postgresError.Code == "23505" {
			httpx.WriteError(w, http.StatusConflict, "username_unavailable")
			return
		}
		a.logger.Error("create player", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if err := a.sessions.Create(r.Context(), w, session.Player{ID: playerID, Username: request.Username}); err != nil {
		a.logger.Error("create session", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, playerResponse{
		ID:          playerID,
		Username:    request.Username,
		DisplayName: request.DisplayName,
		Rating:      1000,
	})
}

func (a *app) login(w http.ResponseWriter, r *http.Request) {
	var request authRequest
	if !httpx.DecodeJSON(w, r, &request) {
		return
	}
	normalized := strings.ToLower(strings.TrimSpace(request.Username))
	if !a.allowLogin(r.Context(), clientIP(r), normalized) {
		httpx.WriteError(w, http.StatusTooManyRequests, "try_again_later")
		return
	}

	var response playerResponse
	var passwordHash string
	var status string
	err := a.db.QueryRow(r.Context(), `
		SELECT id, username, display_name, rating, password_hash, status
		FROM players
		WHERE username_normalized=$1
	`, normalized).Scan(&response.ID, &response.Username, &response.DisplayName, &response.Rating, &passwordHash, &status)

	hashToCheck := passwordHash
	if errors.Is(err, pgx.ErrNoRows) {
		hashToCheck = a.dummyHash
	} else if err != nil {
		a.logger.Error("load player for login", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	valid, verifyErr := security.VerifyPassword(request.Password, hashToCheck)
	if verifyErr != nil {
		a.logger.Error("verify password", "error", verifyErr)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if err != nil || !valid || status != "active" {
		httpx.WriteError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if err := a.sessions.Create(r.Context(), w, session.Player{ID: response.ID, Username: response.Username}); err != nil {
		a.logger.Error("create session", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, response)
}

func (a *app) logout(w http.ResponseWriter, r *http.Request) {
	if err := a.sessions.Delete(r.Context(), w, r); err != nil {
		a.logger.Error("delete session", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) me(w http.ResponseWriter, r *http.Request) {
	current, err := a.sessions.Get(r.Context(), r)
	if err != nil {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	var response playerResponse
	var status string
	err = a.db.QueryRow(r.Context(), `
		SELECT id, username, display_name, rating, status
		FROM players
		WHERE id=$1
	`, current.ID).Scan(&response.ID, &response.Username, &response.DisplayName, &response.Rating, &status)
	if err != nil || status != "active" {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, response)
}

func (a *app) allowLogin(ctx context.Context, ip, username string) bool {
	ipAllowed := incrementLimit(ctx, a.redis, "auth:limit:ip:"+digest(ip), 30, 5*time.Minute)
	userAllowed := incrementLimit(ctx, a.redis, "auth:limit:user:"+digest(username), 8, 5*time.Minute)
	return ipAllowed && userAllowed
}

func incrementLimit(ctx context.Context, client *redis.Client, key string, limit int64, ttl time.Duration) bool {
	count, err := client.Incr(ctx, key).Result()
	if err != nil {
		return false
	}
	if count == 1 {
		_ = client.Expire(ctx, key, ttl).Err()
	}
	return count <= limit
}

func digest(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}

func clientIP(r *http.Request) string {
	if forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0]); forwarded != "" {
		return forwarded
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func (a *app) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := a.db.Ping(ctx); err != nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "postgres_unavailable")
		return
	}
	if err := a.redis.Ping(ctx).Err(); err != nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "redis_unavailable")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func runUntilSignal(logger *slog.Logger, srv *server.Server) {
	errs := make(chan error, 1)
	go func() { errs <- srv.Listen() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errs:
		fatalIf(logger, err)
	case sig := <-signals:
		logger.Info("shutdown requested", "signal", sig.String())
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		fatalIf(logger, srv.Shutdown(ctx))
	}
}

func fatalIf(logger *slog.Logger, err error) {
	if err != nil {
		logger.Error("fatal error", "error", err)
		os.Exit(1)
	}
}
