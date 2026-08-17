package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/redis/go-redis/v9"

	"typerush/backend/internal/config"
	"typerush/backend/internal/httpx"
	"typerush/backend/internal/infra"
	"typerush/backend/internal/protocol"
	"typerush/backend/internal/security"
	"typerush/backend/internal/server"
)

type app struct {
	redis           *redis.Client
	joinTokenSecret []byte
	internalToken   string
	originPatterns  []string
	logger          *slog.Logger
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx := context.Background()
	redisURL, err := config.Required("REDIS_URL")
	fatalIf(logger, err)
	internalToken, err := config.Required("INTERNAL_SERVICE_TOKEN")
	fatalIf(logger, err)
	joinSecret, err := config.Required("JOIN_TOKEN_SECRET")
	fatalIf(logger, err)
	if len(joinSecret) < 32 {
		fatalIf(logger, errors.New("JOIN_TOKEN_SECRET must be at least 32 bytes"))
	}
	redisClient, err := infra.OpenRedis(ctx, redisURL)
	fatalIf(logger, err)
	defer redisClient.Close()

	application := &app{
		redis:           redisClient,
		joinTokenSecret: []byte(joinSecret),
		internalToken:   internalToken,
		originPatterns:  config.CSV("ALLOWED_WS_ORIGINS"),
		logger:          logger,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.HealthHandler("game-gateway"))
	mux.HandleFunc("GET /readyz", application.ready)
	mux.HandleFunc("GET /v1/connect", application.connect)

	srv := server.New(
		config.String("HTTP_ADDR", ":8082"),
		httpx.Middleware(logger, nil, mux),
		logger,
	)
	runUntilSignal(logger, srv)
}

func (a *app) connect(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		if authorization := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(authorization, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
		}
	}
	claims, err := security.VerifyJoinToken(a.joinTokenSecret, token, time.Now())
	if err != nil {
		httpx.WriteError(w, http.StatusUnauthorized, "invalid_join_token")
		return
	}
	route, err := a.loadRoute(r.Context(), claims.RoomID)
	if err != nil || route.MatchID != claims.MatchID || route.ShardID != claims.ShardID || route.Status != "playing" {
		httpx.WriteError(w, http.StatusNotFound, "room_not_found")
		return
	}

	base, err := infra.HTTPToWebSocket(route.InternalAddress)
	if err != nil {
		a.logger.Error("invalid room route", "room_id", claims.RoomID, "error", err)
		httpx.WriteError(w, http.StatusBadGateway, "room_unavailable")
		return
	}
	upstreamURL, err := url.Parse(strings.TrimRight(base, "/") + "/internal/connect")
	if err != nil {
		httpx.WriteError(w, http.StatusBadGateway, "room_unavailable")
		return
	}
	query := upstreamURL.Query()
	query.Set("token", token)
	upstreamURL.RawQuery = query.Encode()
	upstream, _, err := websocket.Dial(r.Context(), upstreamURL.String(), &websocket.DialOptions{
		HTTPHeader:      http.Header{"X-Internal-Token": []string{a.internalToken}},
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		a.logger.Warn("room connection failed", "room_id", claims.RoomID, "shard_id", claims.ShardID, "error", err)
		httpx.WriteError(w, http.StatusBadGateway, "room_unavailable")
		return
	}
	defer upstream.CloseNow()

	downstream, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns:  a.originPatterns,
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		_ = upstream.Close(websocket.StatusNormalClosure, "client handshake failed")
		return
	}
	defer downstream.CloseNow()
	// Client key events are deliberately small. Server snapshots include the
	// deterministic schedule for both players and can exceed the library's
	// 16 KiB default, so the two directions need different bounded limits.
	downstream.SetReadLimit(protocol.MaxClientMessageBytes)
	upstream.SetReadLimit(protocol.MaxServerMessageBytes)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	errorsChannel := make(chan error, 2)
	go func() { errorsChannel <- copyWebSocket(ctx, upstream, downstream) }()
	go func() { errorsChannel <- copyWebSocket(ctx, downstream, upstream) }()
	firstError := <-errorsChannel
	a.logger.Info("game connection closed",
		"match_id", claims.MatchID,
		"room_id", claims.RoomID,
		"player_id", claims.PlayerID,
		"error", firstError,
	)
	cancel()
	status := websocket.CloseStatus(firstError)
	if status == -1 {
		status = websocket.StatusNormalClosure
	}
	_ = downstream.Close(status, "connection closed")
	_ = upstream.Close(status, "connection closed")
}

func copyWebSocket(ctx context.Context, destination, source *websocket.Conn) error {
	for {
		messageType, payload, err := source.Read(ctx)
		if err != nil {
			return err
		}
		writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = destination.Write(writeCtx, messageType, payload)
		cancel()
		if err != nil {
			return err
		}
	}
}

func (a *app) loadRoute(ctx context.Context, roomID string) (protocol.RoomRoute, error) {
	var route protocol.RoomRoute
	payload, err := a.redis.Get(ctx, "room:route:"+roomID).Bytes()
	if err != nil {
		return route, err
	}
	if err := json.Unmarshal(payload, &route); err != nil {
		return route, fmt.Errorf("decode room route: %w", err)
	}
	if time.Now().After(route.ExpiresAt) {
		return route, errors.New("room route expired")
	}
	return route, nil
}

func (a *app) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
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
