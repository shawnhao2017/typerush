package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"typerush/backend/internal/config"
	"typerush/backend/internal/httpx"
	"typerush/backend/internal/ids"
	"typerush/backend/internal/infra"
	"typerush/backend/internal/protocol"
	"typerush/backend/internal/security"
	"typerush/backend/internal/server"
	"typerush/backend/internal/session"
)

var poolValuePattern = regexp.MustCompile(`^[a-z0-9-]{2,24}$`)

type app struct {
	db              *pgxpool.Pool
	redis           *redis.Client
	sessions        session.Manager
	internalToken   string
	joinTokenSecret []byte
	joinTokenTTL    time.Duration
	routeTTL        time.Duration
	publicGameURL   string
	httpClient      *http.Client
	logger          *slog.Logger
}

type createTicketRequest struct {
	Region     string `json:"region"`
	Mode       string `json:"mode"`
	Difficulty string `json:"difficulty"`
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx := context.Background()

	databaseURL, err := config.Required("DATABASE_URL")
	fatalIf(logger, err)
	redisURL, err := config.Required("REDIS_URL")
	fatalIf(logger, err)
	internalToken, err := config.Required("INTERNAL_SERVICE_TOKEN")
	fatalIf(logger, err)
	joinSecret, err := config.Required("JOIN_TOKEN_SECRET")
	fatalIf(logger, err)
	if len(joinSecret) < 32 {
		fatalIf(logger, errors.New("JOIN_TOKEN_SECRET must be at least 32 bytes"))
	}
	sessionTTL, err := config.Duration("SESSION_TTL", 7*24*time.Hour)
	fatalIf(logger, err)
	cookieSecure, err := config.Bool("COOKIE_SECURE", true)
	fatalIf(logger, err)
	joinTTL, err := config.Duration("JOIN_TOKEN_TTL", 5*time.Minute)
	fatalIf(logger, err)
	routeTTL, err := config.Duration("ROOM_ROUTE_TTL", 10*time.Minute)
	fatalIf(logger, err)

	db, err := infra.OpenPostgres(ctx, databaseURL)
	fatalIf(logger, err)
	defer db.Close()
	redisClient, err := infra.OpenRedis(ctx, redisURL)
	fatalIf(logger, err)
	defer redisClient.Close()

	application := &app{
		db:    db,
		redis: redisClient,
		sessions: session.Manager{
			Redis:      redisClient,
			CookieName: config.String("SESSION_COOKIE_NAME", "__Host-session"),
			TTL:        sessionTTL,
			Secure:     cookieSecure,
		},
		internalToken:   internalToken,
		joinTokenSecret: []byte(joinSecret),
		joinTokenTTL:    joinTTL,
		routeTTL:        routeTTL,
		publicGameURL:   config.String("PUBLIC_GAME_WS_URL", "ws://localhost:8082/v1/connect"),
		httpClient:      &http.Client{Timeout: 3 * time.Second},
		logger:          logger,
	}

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go application.matcherLoop(runCtx)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", httpx.HealthHandler("match-service"))
	mux.HandleFunc("GET /readyz", application.ready)
	mux.HandleFunc("POST /v1/matchmaking/tickets", application.createTicket)
	mux.HandleFunc("POST /v1/matchmaking/ai", application.createAIMatch)
	mux.HandleFunc("GET /v1/matchmaking/tickets/{ticketID}", application.getTicket)
	mux.HandleFunc("DELETE /v1/matchmaking/tickets/{ticketID}", application.cancelTicket)
	mux.HandleFunc("GET /v1/matchmaking/tickets/{ticketID}/events", application.ticketEvents)
	mux.HandleFunc("POST /internal/results", httpx.RequireInternalToken(internalToken, application.recordResult))

	srv := server.New(
		config.String("HTTP_ADDR", ":8081"),
		httpx.Middleware(logger, config.CSV("ALLOWED_ORIGINS"), mux),
		logger,
	)
	runUntilSignal(logger, srv, cancel)
}

func (a *app) createTicket(w http.ResponseWriter, r *http.Request) {
	player, ok := a.currentPlayer(w, r)
	if !ok {
		return
	}
	var request createTicketRequest
	if !httpx.DecodeJSON(w, r, &request) {
		return
	}
	request.Region = normalizeOr(request.Region, "cn-east")
	request.Mode = normalizeOr(request.Mode, "classic")
	request.Difficulty = normalizeOr(request.Difficulty, "normal")
	if !poolValuePattern.MatchString(request.Region) ||
		!poolValuePattern.MatchString(request.Mode) ||
		(request.Difficulty != "easy" && request.Difficulty != "normal" && request.Difficulty != "hard") {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_match_preferences")
		return
	}
	var status string
	if err := a.db.QueryRow(r.Context(), `SELECT status FROM players WHERE id=$1`, player.ID).Scan(&status); err != nil || status != "active" {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}

	ticketID, err := ids.New("t")
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	playerKey := "match:player:" + player.ID
	acquired, err := a.redis.SetNX(r.Context(), playerKey, ticketID, 15*time.Minute).Result()
	if err != nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "matchmaking_unavailable")
		return
	}
	if !acquired {
		existingID, _ := a.redis.Get(r.Context(), playerKey).Result()
		if existing, loadErr := a.loadTicket(r.Context(), existingID); loadErr == nil {
			httpx.WriteJSON(w, http.StatusConflict, existing)
			return
		}
		_ = a.redis.Del(r.Context(), playerKey).Err()
		httpx.WriteError(w, http.StatusConflict, "already_queued")
		return
	}

	ticket := protocol.Ticket{
		ID:         ticketID,
		PlayerID:   player.ID,
		Region:     request.Region,
		Mode:       request.Mode,
		Difficulty: request.Difficulty,
		Status:     "waiting",
		CreatedAt:  time.Now().UTC(),
	}
	pool := queueKey(ticket)
	payload, _ := json.Marshal(ticket)
	pipeline := a.redis.TxPipeline()
	pipeline.Set(r.Context(), ticketKey(ticket.ID), payload, 15*time.Minute)
	pipeline.SAdd(r.Context(), "match:pools", pool)
	pipeline.ZAdd(r.Context(), pool, redis.Z{Score: float64(ticket.CreatedAt.UnixMilli()), Member: ticket.ID})
	if _, err := pipeline.Exec(r.Context()); err != nil {
		_ = a.redis.Del(r.Context(), playerKey).Err()
		httpx.WriteError(w, http.StatusServiceUnavailable, "matchmaking_unavailable")
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, ticket)
}

func (a *app) createAIMatch(w http.ResponseWriter, r *http.Request) {
	player, ok := a.currentPlayer(w, r)
	if !ok {
		return
	}
	var request createTicketRequest
	if !httpx.DecodeJSON(w, r, &request) {
		return
	}
	request.Region = normalizeOr(request.Region, "cn-east")
	request.Difficulty = normalizeOr(request.Difficulty, "normal")
	if !poolValuePattern.MatchString(request.Region) ||
		(request.Difficulty != "easy" && request.Difficulty != "normal" && request.Difficulty != "hard") {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_match_preferences")
		return
	}
	var displayName, status string
	if err := a.db.QueryRow(r.Context(), `SELECT display_name, status FROM players WHERE id=$1`, player.ID).Scan(&displayName, &status); err != nil || status != "active" {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}

	ticketID, err := ids.New("t")
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	playerKey := "match:player:" + player.ID
	acquired, err := a.redis.SetNX(r.Context(), playerKey, ticketID, 15*time.Minute).Result()
	if err != nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "matchmaking_unavailable")
		return
	}
	if !acquired {
		existingID, _ := a.redis.Get(r.Context(), playerKey).Result()
		if existing, loadErr := a.loadTicket(r.Context(), existingID); loadErr == nil {
			httpx.WriteJSON(w, http.StatusConflict, existing)
			return
		}
		_ = a.redis.Del(r.Context(), playerKey).Err()
		httpx.WriteError(w, http.StatusConflict, "already_queued")
		return
	}

	ticket := protocol.Ticket{
		ID:         ticketID,
		PlayerID:   player.ID,
		Region:     request.Region,
		Mode:       "ai",
		Difficulty: request.Difficulty,
		Status:     "waiting",
		CreatedAt:  time.Now().UTC(),
	}
	assignment, err := a.allocateAIMatch(r.Context(), ticket, displayName)
	if err != nil {
		_ = a.redis.Del(r.Context(), playerKey).Err()
		a.logger.Warn("allocate AI match", "player_id", player.ID, "error", err)
		httpx.WriteError(w, http.StatusServiceUnavailable, "matchmaking_unavailable")
		return
	}
	ticket.Status = "matched"
	ticket.Assignment = assignment
	payload, _ := json.Marshal(ticket)
	pipeline := a.redis.TxPipeline()
	pipeline.Set(r.Context(), ticketKey(ticket.ID), payload, a.routeTTL)
	pipeline.Del(r.Context(), playerKey)
	if _, err := pipeline.Exec(r.Context()); err != nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "matchmaking_unavailable")
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, ticket)
}

func (a *app) getTicket(w http.ResponseWriter, r *http.Request) {
	player, ok := a.currentPlayer(w, r)
	if !ok {
		return
	}
	ticket, err := a.loadTicket(r.Context(), r.PathValue("ticketID"))
	if err != nil || ticket.PlayerID != player.ID {
		httpx.WriteError(w, http.StatusNotFound, "ticket_not_found")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ticket)
}

func (a *app) cancelTicket(w http.ResponseWriter, r *http.Request) {
	player, ok := a.currentPlayer(w, r)
	if !ok {
		return
	}
	ticket, err := a.loadTicket(r.Context(), r.PathValue("ticketID"))
	if err != nil || ticket.PlayerID != player.ID {
		httpx.WriteError(w, http.StatusNotFound, "ticket_not_found")
		return
	}
	if ticket.Status != "waiting" {
		httpx.WriteError(w, http.StatusConflict, "ticket_already_matched")
		return
	}
	pipeline := a.redis.TxPipeline()
	pipeline.ZRem(r.Context(), queueKey(ticket), ticket.ID)
	pipeline.Del(r.Context(), ticketKey(ticket.ID), "match:player:"+player.ID)
	if _, err := pipeline.Exec(r.Context()); err != nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "matchmaking_unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) ticketEvents(w http.ResponseWriter, r *http.Request) {
	player, ok := a.currentPlayer(w, r)
	if !ok {
		return
	}
	ticketID := r.PathValue("ticketID")
	ticket, err := a.loadTicket(r.Context(), ticketID)
	if err != nil || ticket.PlayerID != player.ID {
		httpx.WriteError(w, http.StatusNotFound, "ticket_not_found")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		httpx.WriteError(w, http.StatusNotImplemented, "streaming_unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")

	writeSSE(w, "ticket", ticket)
	flusher.Flush()
	if ticket.Status == "matched" {
		return
	}

	pubsub := a.redis.Subscribe(r.Context(), ticketChannel(ticketID))
	defer pubsub.Close()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		case message, open := <-pubsub.Channel():
			if !open {
				return
			}
			var updated protocol.Ticket
			if json.Unmarshal([]byte(message.Payload), &updated) != nil {
				continue
			}
			writeSSE(w, "ticket", updated)
			flusher.Flush()
			if updated.Status == "matched" {
				return
			}
		}
	}
}

func (a *app) matcherLoop(ctx context.Context) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pools, err := a.redis.SMembers(ctx, "match:pools").Result()
			if err != nil {
				a.logger.Warn("list matchmaking pools", "error", err)
				continue
			}
			for _, pool := range pools {
				if err := a.matchPool(ctx, pool); err != nil {
					a.logger.Warn("match pool failed", "pool", pool, "error", err)
				}
			}
		}
	}
}

func (a *app) matchPool(ctx context.Context, pool string) error {
	for {
		if count, err := a.redis.ZCard(ctx, pool).Result(); err != nil || count < 2 {
			return err
		}
		entries, err := a.redis.ZPopMin(ctx, pool, 2).Result()
		if err != nil {
			return err
		}
		if len(entries) < 2 {
			for _, entry := range entries {
				_ = a.redis.ZAdd(ctx, pool, entry).Err()
			}
			return nil
		}

		first, firstErr := a.loadTicket(ctx, entries[0].Member.(string))
		second, secondErr := a.loadTicket(ctx, entries[1].Member.(string))
		if firstErr != nil || secondErr != nil || first.Status != "waiting" || second.Status != "waiting" || first.PlayerID == second.PlayerID {
			a.requeueValid(ctx, pool, entries, first, firstErr, second, secondErr)
			continue
		}
		if err := a.allocateMatch(ctx, first, second); err != nil {
			_ = a.redis.ZAdd(ctx, pool, entries...).Err()
			return err
		}
	}
}

func (a *app) allocateMatch(ctx context.Context, first, second protocol.Ticket) error {
	shards, err := a.redis.ZRange(ctx, "room:shards", 0, 9).Result()
	if err != nil {
		return err
	}
	if len(shards) == 0 {
		return errors.New("no room shard available")
	}
	matchID, err := ids.New("m")
	if err != nil {
		return err
	}
	var firstDisplayName, secondDisplayName string
	if err := a.db.QueryRow(ctx, `
		SELECT
			(SELECT display_name FROM players WHERE id=$1),
			(SELECT display_name FROM players WHERE id=$2)
	`, first.PlayerID, second.PlayerID).Scan(&firstDisplayName, &secondDisplayName); err != nil {
		return fmt.Errorf("load player display names: %w", err)
	}
	request := protocol.CreateRoomRequest{
		MatchID:         matchID,
		DurationSeconds: 60,
		Difficulty:      first.Difficulty,
		Players: []protocol.RoomPlayer{
			{PlayerID: first.PlayerID, DisplayName: firstDisplayName, Seat: 1},
			{PlayerID: second.PlayerID, DisplayName: secondDisplayName, Seat: 2},
		},
	}

	var roomResponse protocol.CreateRoomResponse
	var allocatedAddress string
	for _, shardID := range shards {
		fields, loadErr := a.redis.HGetAll(ctx, "room:shard:"+shardID).Result()
		if loadErr != nil || fields["draining"] == "true" {
			continue
		}
		heartbeat, _ := strconv.ParseInt(fields["heartbeat"], 10, 64)
		capacity, _ := strconv.Atoi(fields["capacity"])
		active, _ := strconv.Atoi(fields["active"])
		if time.Since(time.UnixMilli(heartbeat)) > 10*time.Second || capacity <= active || fields["address"] == "" {
			continue
		}
		response, createErr := a.createRoomOnShard(ctx, fields["address"], request)
		if createErr == nil {
			roomResponse = response
			allocatedAddress = fields["address"]
			break
		}
	}
	if roomResponse.RoomID == "" {
		return errors.New("all room shards rejected allocation")
	}

	if err := a.persistAllocation(ctx, matchID, roomResponse.RoomID, first, second); err != nil {
		a.deleteRoomOnShard(ctx, allocatedAddress, roomResponse.RoomID)
		return err
	}
	now := time.Now().UTC()
	expiresAt := now.Add(a.joinTokenTTL)
	firstToken, err := a.makeJoinToken(first.PlayerID, matchID, roomResponse, 1, now, expiresAt)
	if err != nil {
		return err
	}
	secondToken, err := a.makeJoinToken(second.PlayerID, matchID, roomResponse, 2, now, expiresAt)
	if err != nil {
		return err
	}
	first.Status = "matched"
	second.Status = "matched"
	first.Assignment = &protocol.Assignment{
		MatchID: matchID, RoomID: roomResponse.RoomID, Endpoint: a.publicGameURL,
		JoinToken: firstToken, ExpiresAt: expiresAt, ProtocolVersion: protocol.Version, Mode: "classic",
	}
	second.Assignment = &protocol.Assignment{
		MatchID: matchID, RoomID: roomResponse.RoomID, Endpoint: a.publicGameURL,
		JoinToken: secondToken, ExpiresAt: expiresAt, ProtocolVersion: protocol.Version, Mode: "classic",
	}
	route := protocol.RoomRoute{
		RoomID:          roomResponse.RoomID,
		MatchID:         matchID,
		ShardID:         roomResponse.ShardID,
		InternalAddress: roomResponse.InternalAddress,
		Status:          "playing",
		ExpiresAt:       now.Add(a.routeTTL),
	}
	routePayload, _ := json.Marshal(route)
	firstPayload, _ := json.Marshal(first)
	secondPayload, _ := json.Marshal(second)
	pipeline := a.redis.TxPipeline()
	pipeline.Set(ctx, roomRouteKey(roomResponse.RoomID), routePayload, a.routeTTL)
	pipeline.Set(ctx, ticketKey(first.ID), firstPayload, a.routeTTL)
	pipeline.Set(ctx, ticketKey(second.ID), secondPayload, a.routeTTL)
	pipeline.Del(ctx, "match:player:"+first.PlayerID, "match:player:"+second.PlayerID)
	pipeline.Publish(ctx, ticketChannel(first.ID), firstPayload)
	pipeline.Publish(ctx, ticketChannel(second.ID), secondPayload)
	_, err = pipeline.Exec(ctx)
	return err
}

func (a *app) allocateAIMatch(ctx context.Context, ticket protocol.Ticket, displayName string) (*protocol.Assignment, error) {
	shards, err := a.redis.ZRange(ctx, "room:shards", 0, 9).Result()
	if err != nil {
		return nil, err
	}
	if len(shards) == 0 {
		return nil, errors.New("no room shard available")
	}
	matchID, err := ids.New("m")
	if err != nil {
		return nil, err
	}
	botNames := map[string]string{"easy": "AI · MINT", "normal": "AI · PULSE", "hard": "AI · RUSH"}
	request := protocol.CreateRoomRequest{
		MatchID:         matchID,
		DurationSeconds: 60,
		Difficulty:      ticket.Difficulty,
		Players: []protocol.RoomPlayer{
			{PlayerID: ticket.PlayerID, DisplayName: displayName, Seat: 1},
			{PlayerID: "bot:" + ticket.Difficulty, DisplayName: botNames[ticket.Difficulty], Seat: 2, IsBot: true},
		},
	}

	var roomResponse protocol.CreateRoomResponse
	var allocatedAddress string
	for _, shardID := range shards {
		fields, loadErr := a.redis.HGetAll(ctx, "room:shard:"+shardID).Result()
		if loadErr != nil || fields["draining"] == "true" {
			continue
		}
		heartbeat, _ := strconv.ParseInt(fields["heartbeat"], 10, 64)
		capacity, _ := strconv.Atoi(fields["capacity"])
		active, _ := strconv.Atoi(fields["active"])
		if time.Since(time.UnixMilli(heartbeat)) > 10*time.Second || capacity <= active || fields["address"] == "" {
			continue
		}
		response, createErr := a.createRoomOnShard(ctx, fields["address"], request)
		if createErr == nil {
			roomResponse = response
			allocatedAddress = fields["address"]
			break
		}
	}
	if roomResponse.RoomID == "" {
		return nil, errors.New("all room shards rejected AI allocation")
	}
	if err := a.persistAIAllocation(ctx, matchID, roomResponse.RoomID, ticket); err != nil {
		a.deleteRoomOnShard(ctx, allocatedAddress, roomResponse.RoomID)
		return nil, err
	}

	now := time.Now().UTC()
	expiresAt := now.Add(a.joinTokenTTL)
	joinToken, err := a.makeJoinToken(ticket.PlayerID, matchID, roomResponse, 1, now, expiresAt)
	if err != nil {
		a.deleteRoomOnShard(ctx, allocatedAddress, roomResponse.RoomID)
		return nil, err
	}
	route := protocol.RoomRoute{
		RoomID:          roomResponse.RoomID,
		MatchID:         matchID,
		ShardID:         roomResponse.ShardID,
		InternalAddress: roomResponse.InternalAddress,
		Status:          "playing",
		ExpiresAt:       now.Add(a.routeTTL),
	}
	routePayload, _ := json.Marshal(route)
	if err := a.redis.Set(ctx, roomRouteKey(roomResponse.RoomID), routePayload, a.routeTTL).Err(); err != nil {
		a.deleteRoomOnShard(ctx, allocatedAddress, roomResponse.RoomID)
		return nil, err
	}
	return &protocol.Assignment{
		MatchID: matchID, RoomID: roomResponse.RoomID, Endpoint: a.publicGameURL,
		JoinToken: joinToken, ExpiresAt: expiresAt, ProtocolVersion: protocol.Version, Mode: "ai",
	}, nil
}

func (a *app) createRoomOnShard(ctx context.Context, address string, payload protocol.CreateRoomRequest) (protocol.CreateRoomResponse, error) {
	var result protocol.CreateRoomResponse
	body, _ := json.Marshal(payload)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(address, "/")+"/internal/rooms", bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Internal-Token", a.internalToken)
	response, err := a.httpClient.Do(request)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return result, fmt.Errorf("room shard returned %s", response.Status)
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return result, err
	}
	return result, nil
}

func (a *app) deleteRoomOnShard(ctx context.Context, address, roomID string) {
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete, strings.TrimRight(address, "/")+"/internal/rooms/"+roomID, nil)
	if err != nil {
		return
	}
	request.Header.Set("X-Internal-Token", a.internalToken)
	response, err := a.httpClient.Do(request)
	if err == nil {
		_ = response.Body.Close()
	}
}

func (a *app) persistAllocation(ctx context.Context, matchID, roomID string, first, second protocol.Ticket) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `
		INSERT INTO matches(id, room_id, region, mode, difficulty, duration_seconds, status)
		VALUES($1, $2, $3, $4, $5, 60, 'allocated')
	`, matchID, roomID, first.Region, first.Mode, first.Difficulty)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO match_players(match_id, player_id, seat)
		VALUES($1, $2, 1), ($1, $3, 2)
	`, matchID, first.PlayerID, second.PlayerID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (a *app) persistAIAllocation(ctx context.Context, matchID, roomID string, ticket protocol.Ticket) error {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `
		INSERT INTO matches(id, room_id, region, mode, difficulty, duration_seconds, status)
		VALUES($1, $2, $3, 'ai', $4, 60, 'allocated')
	`, matchID, roomID, ticket.Region, ticket.Difficulty); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO match_players(match_id, player_id, seat)
		VALUES($1, $2, 1)
	`, matchID, ticket.PlayerID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (a *app) makeJoinToken(playerID, matchID string, room protocol.CreateRoomResponse, seat int, issuedAt, expiresAt time.Time) (string, error) {
	nonce, err := ids.New("n")
	if err != nil {
		return "", err
	}
	return security.SignJoinToken(a.joinTokenSecret, security.JoinClaims{
		PlayerID:  playerID,
		MatchID:   matchID,
		RoomID:    room.RoomID,
		ShardID:   room.ShardID,
		Seat:      seat,
		Nonce:     nonce,
		IssuedAt:  issuedAt.Unix(),
		ExpiresAt: expiresAt.Unix(),
	})
}

func (a *app) recordResult(w http.ResponseWriter, r *http.Request) {
	var result protocol.MatchResult
	if !httpx.DecodeJSON(w, r, &result) {
		return
	}
	if result.MatchID == "" || result.RoomID == "" || len(result.Players) != 2 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_result")
		return
	}
	payload, _ := json.Marshal(result)
	tx, err := a.db.Begin(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	defer tx.Rollback(r.Context())
	command, err := tx.Exec(r.Context(), `
		UPDATE matches
		SET status='finished', result=$1, finished_at=$2
		WHERE id=$3 AND room_id=$4 AND status <> 'finished'
	`, payload, result.FinishedAt, result.MatchID, result.RoomID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if command.RowsAffected() > 0 {
		for _, player := range result.Players {
			if _, err := tx.Exec(r.Context(), `
				UPDATE match_players SET score=$1, outcome=$2
				WHERE match_id=$3 AND player_id=$4 AND seat=$5
			`, player.Score, player.Outcome, result.MatchID, player.PlayerID, player.Seat); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
				return
			}
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	_ = a.redis.Del(r.Context(), roomRouteKey(result.RoomID)).Err()
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) currentPlayer(w http.ResponseWriter, r *http.Request) (session.Player, bool) {
	player, err := a.sessions.Get(r.Context(), r)
	if err != nil {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated")
		return player, false
	}
	return player, true
}

func (a *app) loadTicket(ctx context.Context, id string) (protocol.Ticket, error) {
	var ticket protocol.Ticket
	if id == "" {
		return ticket, redis.Nil
	}
	payload, err := a.redis.Get(ctx, ticketKey(id)).Bytes()
	if err != nil {
		return ticket, err
	}
	if err := json.Unmarshal(payload, &ticket); err != nil {
		return ticket, err
	}
	return ticket, nil
}

func (a *app) requeueValid(ctx context.Context, pool string, entries []redis.Z, first protocol.Ticket, firstErr error, second protocol.Ticket, secondErr error) {
	if firstErr == nil && first.Status == "waiting" {
		_ = a.redis.ZAdd(ctx, pool, entries[0]).Err()
	}
	if secondErr == nil && second.Status == "waiting" {
		_ = a.redis.ZAdd(ctx, pool, entries[1]).Err()
	}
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

func normalizeOr(value, fallback string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return fallback
	}
	return value
}

func queueKey(ticket protocol.Ticket) string {
	return "match:queue:" + ticket.Region + ":" + ticket.Mode + ":" + ticket.Difficulty
}

func ticketKey(id string) string {
	return "match:ticket:" + id
}

func ticketChannel(id string) string {
	return "match:ticket-events:" + id
}

func roomRouteKey(id string) string {
	return "room:route:" + id
}

func writeSSE(w http.ResponseWriter, event string, value any) {
	payload, _ := json.Marshal(value)
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload)
}

func runUntilSignal(logger *slog.Logger, srv *server.Server, cancel context.CancelFunc) {
	errs := make(chan error, 1)
	go func() { errs <- srv.Listen() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errs:
		fatalIf(logger, err)
	case sig := <-signals:
		logger.Info("shutdown requested", "signal", sig.String())
		cancel()
		ctx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer shutdownCancel()
		fatalIf(logger, srv.Shutdown(ctx))
	}
}

func fatalIf(logger *slog.Logger, err error) {
	if err != nil {
		logger.Error("fatal error", "error", err)
		os.Exit(1)
	}
}
