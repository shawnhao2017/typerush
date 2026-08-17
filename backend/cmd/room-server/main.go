package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/redis/go-redis/v9"

	"typerush/backend/internal/config"
	"typerush/backend/internal/game"
	"typerush/backend/internal/httpx"
	"typerush/backend/internal/ids"
	"typerush/backend/internal/infra"
	"typerush/backend/internal/protocol"
	"typerush/backend/internal/security"
	"typerush/backend/internal/server"
)

type clientMessage struct {
	Type string `json:"type"`
	Seq  uint64 `json:"seq"`
	Key  string `json:"key"`
}

type clientConnection struct {
	playerID string
	socket   *websocket.Conn
	mu       sync.Mutex
}

func (c *clientConnection) send(message any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return wsjson.Write(ctx, c.socket, message)
}

type hostedRoom struct {
	game       *game.Match
	createdAt  time.Time
	finishedAt time.Time
	mu         sync.Mutex
	clients    map[string]*clientConnection
}

type roomManager struct {
	mu                sync.RWMutex
	rooms             map[string]*hostedRoom
	shardID           string
	internalAddress   string
	capacity          int
	tokenSecret       []byte
	internalToken     string
	resultCallbackURL string
	httpClient        *http.Client
	logger            *slog.Logger
	wordBank          game.WordBank
	draining          atomic.Bool
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx := context.Background()

	redisURL, err := config.Required("REDIS_URL")
	fatalIf(logger, err)
	internalToken, err := config.Required("INTERNAL_SERVICE_TOKEN")
	fatalIf(logger, err)
	tokenSecret, err := config.Required("JOIN_TOKEN_SECRET")
	fatalIf(logger, err)
	if len(tokenSecret) < 32 {
		fatalIf(logger, errors.New("JOIN_TOKEN_SECRET must be at least 32 bytes"))
	}
	internalAddress, err := config.Required("ADVERTISE_ADDRESS")
	fatalIf(logger, err)
	if _, err := url.ParseRequestURI(internalAddress); err != nil {
		fatalIf(logger, fmt.Errorf("invalid ADVERTISE_ADDRESS: %w", err))
	}
	capacity, err := config.Int("ROOM_CAPACITY", 200)
	fatalIf(logger, err)
	drainTimeout, err := config.Duration("DRAIN_TIMEOUT", 90*time.Second)
	fatalIf(logger, err)
	wordBank, err := game.LoadWordBank(config.String("WORD_BANK_PATH", "/etc/type-rush/word-banks.ts"))
	fatalIf(logger, err)
	redisClient, err := infra.OpenRedis(ctx, redisURL)
	fatalIf(logger, err)
	defer redisClient.Close()

	shardID := config.String("SHARD_ID", "")
	if shardID == "" {
		hostname, hostErr := os.Hostname()
		fatalIf(logger, hostErr)
		shardID = hostname
	}

	manager := &roomManager{
		rooms:             make(map[string]*hostedRoom),
		shardID:           shardID,
		internalAddress:   strings.TrimRight(internalAddress, "/"),
		capacity:          capacity,
		tokenSecret:       []byte(tokenSecret),
		internalToken:     internalToken,
		resultCallbackURL: config.String("RESULT_CALLBACK_URL", ""),
		httpClient:        &http.Client{Timeout: 5 * time.Second},
		logger:            logger,
		wordBank:          wordBank,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.HealthHandler("room-server"))
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if manager.draining.Load() {
			httpx.WriteError(w, http.StatusServiceUnavailable, "draining")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ready", "activeRooms": manager.activeRooms()})
	})
	mux.HandleFunc("POST /internal/rooms", httpx.RequireInternalToken(internalToken, manager.createRoom))
	mux.HandleFunc("DELETE /internal/rooms/{roomID}", httpx.RequireInternalToken(internalToken, manager.deleteRoom))
	mux.HandleFunc("POST /internal/drain", httpx.RequireInternalToken(internalToken, manager.drain))
	mux.HandleFunc("GET /internal/connect", manager.connect)

	srv := server.New(
		config.String("HTTP_ADDR", ":8090"),
		httpx.Middleware(logger, nil, mux),
		logger,
	)

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go manager.tick(runCtx)
	go manager.heartbeat(runCtx, redisClient)

	errs := make(chan error, 1)
	go func() { errs <- srv.Listen() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errs:
		fatalIf(logger, err)
	case sig := <-signals:
		logger.Info("draining room server", "signal", sig.String(), "active_rooms", manager.activeRooms())
		manager.draining.Store(true)
		_ = redisClient.ZRem(context.Background(), "room:shards", manager.shardID).Err()
		deadline := time.Now().Add(drainTimeout)
		for manager.activeRooms() > 0 && time.Now().Before(deadline) {
			time.Sleep(500 * time.Millisecond)
		}
		cancel()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		fatalIf(logger, srv.Shutdown(shutdownCtx))
	}
}

func (m *roomManager) createRoom(w http.ResponseWriter, r *http.Request) {
	if m.draining.Load() {
		httpx.WriteError(w, http.StatusServiceUnavailable, "draining")
		return
	}
	if m.activeRooms() >= m.capacity {
		httpx.WriteError(w, http.StatusConflict, "room_capacity_reached")
		return
	}
	var request protocol.CreateRoomRequest
	if !httpx.DecodeJSON(w, r, &request) {
		return
	}
	if request.MatchID == "" || len(request.Players) != 2 || request.DurationSeconds < 30 || request.DurationSeconds > 180 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_room")
		return
	}
	roomID, err := ids.New("r")
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	match, err := game.NewMatch(
		request.MatchID,
		roomID,
		request.Difficulty,
		time.Duration(request.DurationSeconds)*time.Second,
		time.Now().UnixNano(),
		request.Players,
		m.wordBank,
	)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_room")
		return
	}
	m.mu.Lock()
	if m.draining.Load() || len(m.rooms) >= m.capacity {
		m.mu.Unlock()
		httpx.WriteError(w, http.StatusConflict, "room_capacity_reached")
		return
	}
	m.rooms[roomID] = &hostedRoom{
		game:      match,
		createdAt: time.Now().UTC(),
		clients:   make(map[string]*clientConnection, 2),
	}
	m.mu.Unlock()
	httpx.WriteJSON(w, http.StatusCreated, protocol.CreateRoomResponse{
		RoomID:          roomID,
		ShardID:         m.shardID,
		InternalAddress: m.internalAddress,
	})
}

func (m *roomManager) deleteRoom(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("roomID")
	m.mu.Lock()
	room := m.rooms[roomID]
	delete(m.rooms, roomID)
	m.mu.Unlock()
	if room != nil {
		room.closeClients(websocket.StatusGoingAway, "room removed")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *roomManager) drain(w http.ResponseWriter, _ *http.Request) {
	m.draining.Store(true)
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"status": "draining", "activeRooms": m.activeRooms()})
}

func (m *roomManager) connect(w http.ResponseWriter, r *http.Request) {
	if m.internalToken == "" || r.Header.Get("X-Internal-Token") != m.internalToken {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	token := r.URL.Query().Get("token")
	claims, err := security.VerifyJoinToken(m.tokenSecret, token, time.Now())
	if err != nil || claims.ShardID != m.shardID {
		httpx.WriteError(w, http.StatusUnauthorized, "invalid_join_token")
		return
	}
	m.mu.RLock()
	room := m.rooms[claims.RoomID]
	m.mu.RUnlock()
	if room == nil || room.game.Snapshot(time.Now()).MatchID != claims.MatchID {
		httpx.WriteError(w, http.StatusNotFound, "room_not_found")
		return
	}

	socket, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionContextTakeover,
	})
	if err != nil {
		return
	}
	socket.SetReadLimit(protocol.MaxClientMessageBytes)
	client := &clientConnection{playerID: claims.PlayerID, socket: socket}
	if err := room.attach(client, claims.Seat); err != nil {
		_ = socket.Close(websocket.StatusPolicyViolation, "player is not assigned to room")
		return
	}
	defer room.detach(client)

	_ = client.send(map[string]any{
		"type": "hello",
		"data": map[string]any{
			"playerId":        claims.PlayerID,
			"roomId":          claims.RoomID,
			"matchId":         claims.MatchID,
			"seat":            claims.Seat,
			"protocolVersion": protocol.Version,
		},
	})
	_ = client.send(map[string]any{"type": "snapshot", "data": room.game.Snapshot(time.Now())})
	room.broadcastSnapshot()

	for {
		var message clientMessage
		if err := wsjson.Read(r.Context(), socket, &message); err != nil {
			m.logger.Info("room connection closed",
				"match_id", claims.MatchID,
				"room_id", claims.RoomID,
				"player_id", claims.PlayerID,
				"error", err,
			)
			return
		}
		switch message.Type {
		case "ready":
			_, err = room.game.Ready(claims.PlayerID, time.Now())
		case "key":
			err = room.game.ApplyKey(claims.PlayerID, message.Seq, message.Key, time.Now())
		case "ping":
			_ = client.send(map[string]any{"type": "pong", "serverTime": time.Now().UTC()})
			continue
		default:
			err = errors.New("unsupported message type")
		}
		if err != nil {
			_ = client.send(map[string]any{"type": "error", "error": err.Error()})
			continue
		}
		room.broadcastSnapshot()
	}
}

func (r *hostedRoom) attach(client *clientConnection, seat int) error {
	snapshot := r.game.Snapshot(time.Now())
	valid := false
	for _, player := range snapshot.Players {
		if player.PlayerID == client.playerID && player.Seat == seat {
			valid = true
			break
		}
	}
	if !valid {
		return game.ErrUnknownPlayer
	}
	r.mu.Lock()
	previous := r.clients[client.playerID]
	r.clients[client.playerID] = client
	r.mu.Unlock()
	if previous != nil {
		_ = previous.socket.Close(websocket.StatusPolicyViolation, "connection replaced")
	}
	return r.game.SetConnected(client.playerID, true)
}

func (r *hostedRoom) detach(client *clientConnection) {
	r.mu.Lock()
	if r.clients[client.playerID] == client {
		delete(r.clients, client.playerID)
		_ = r.game.SetConnected(client.playerID, false)
	}
	r.mu.Unlock()
	r.broadcastSnapshot()
}

func (r *hostedRoom) broadcastSnapshot() {
	message := map[string]any{"type": "snapshot", "data": r.game.Snapshot(time.Now())}
	r.mu.Lock()
	clients := make([]*clientConnection, 0, len(r.clients))
	for _, client := range r.clients {
		clients = append(clients, client)
	}
	r.mu.Unlock()
	for _, client := range clients {
		if err := client.send(message); err != nil {
			_ = client.socket.Close(websocket.StatusInternalError, "write failed")
		}
	}
}

func (r *hostedRoom) closeClients(code websocket.StatusCode, reason string) {
	r.mu.Lock()
	clients := make([]*clientConnection, 0, len(r.clients))
	for _, client := range r.clients {
		clients = append(clients, client)
	}
	r.clients = make(map[string]*clientConnection)
	r.mu.Unlock()
	for _, client := range clients {
		_ = client.socket.Close(code, reason)
	}
}

func (m *roomManager) tick(ctx context.Context) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			m.mu.RLock()
			rooms := make(map[string]*hostedRoom, len(m.rooms))
			for id, room := range m.rooms {
				rooms[id] = room
			}
			m.mu.RUnlock()
			for roomID, room := range rooms {
				phaseChanged := room.game.Tick(now)
				if phaseChanged {
					room.broadcastSnapshot()
				}
				if result, ok := room.game.Result(now, "completed"); ok {
					room.finishedAt = now
					go m.deliverResult(result)
					room.broadcastSnapshot()
				}
				if (!room.finishedAt.IsZero() && now.Sub(room.finishedAt) > 30*time.Second) ||
					(room.game.Phase() == game.PhaseWaiting && now.Sub(room.createdAt) > 2*time.Minute) {
					m.mu.Lock()
					if m.rooms[roomID] == room {
						delete(m.rooms, roomID)
					}
					m.mu.Unlock()
					room.closeClients(websocket.StatusNormalClosure, "room expired")
				}
			}
		}
	}
}

func (m *roomManager) deliverResult(result protocol.MatchResult) {
	if m.resultCallbackURL == "" {
		m.logger.Info("match result produced", "match_id", result.MatchID, "room_id", result.RoomID)
		return
	}
	payload, _ := json.Marshal(result)
	for attempt := 1; attempt <= 3; attempt++ {
		request, err := http.NewRequest(http.MethodPost, m.resultCallbackURL, bytes.NewReader(payload))
		if err == nil {
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("X-Internal-Token", m.internalToken)
			response, requestErr := m.httpClient.Do(request)
			if requestErr == nil {
				_ = response.Body.Close()
				if response.StatusCode >= 200 && response.StatusCode < 300 {
					return
				}
				err = fmt.Errorf("result callback returned %s", response.Status)
			} else {
				err = requestErr
			}
		}
		m.logger.Warn("result delivery failed", "attempt", attempt, "match_id", result.MatchID, "error", err)
		time.Sleep(time.Duration(attempt) * 300 * time.Millisecond)
	}
}

func (m *roomManager) heartbeat(ctx context.Context, client *redis.Client) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		m.writeHeartbeat(ctx, client)
		select {
		case <-ctx.Done():
			_ = client.ZRem(context.Background(), "room:shards", m.shardID).Err()
			return
		case <-ticker.C:
		}
	}
}

func (m *roomManager) writeHeartbeat(ctx context.Context, client *redis.Client) {
	active := m.activeRooms()
	key := "room:shard:" + m.shardID
	values := map[string]any{
		"address":   m.internalAddress,
		"capacity":  m.capacity,
		"active":    active,
		"draining":  strconv.FormatBool(m.draining.Load()),
		"heartbeat": time.Now().UnixMilli(),
	}
	pipeline := client.Pipeline()
	pipeline.HSet(ctx, key, values)
	pipeline.Expire(ctx, key, 12*time.Second)
	if m.draining.Load() {
		pipeline.ZRem(ctx, "room:shards", m.shardID)
	} else {
		pipeline.ZAdd(ctx, "room:shards", redis.Z{Score: float64(active), Member: m.shardID})
	}
	if _, err := pipeline.Exec(ctx); err != nil && !errors.Is(err, context.Canceled) {
		m.logger.Warn("room shard heartbeat failed", "error", err)
	}
}

func (m *roomManager) activeRooms() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.rooms)
}

func fatalIf(logger *slog.Logger, err error) {
	if err != nil {
		logger.Error("fatal error", "error", err)
		os.Exit(1)
	}
}
