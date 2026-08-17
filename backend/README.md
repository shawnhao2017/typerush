# Type Rush backend

This directory contains the Kubernetes-ready backend for the 1v1 game. Every
service is a statically linked Go binary and has its own container image.

## Components

| Image | Default port | Responsibility |
| --- | ---: | --- |
| `platform-api` | 8080 | Username/password registration, login, logout and player profile |
| `match-service` | 8081 | Match tickets, SSE assignment, room allocation and result persistence |
| `game-gateway` | 8082 | Public WebSocket endpoint and room-aware reconnect routing |
| `room-server` | 8090 | Multi-room authoritative game shard, reconnect state and graceful drain |
| `db-migrate` | — | Idempotent PostgreSQL schema migration job |

PostgreSQL is authoritative for users and match history. Redis contains login
sessions, matchmaking tickets, room shard heartbeats and `roomId -> shard`
routes.

## Build

From this directory:

```bash
make test
make images IMAGE_PREFIX=type-rush IMAGE_TAG=ack-amd64 PLATFORM=linux/amd64
```

The resulting local image names are:

```text
type-rush/platform-api:ack-amd64
type-rush/match-service:ack-amd64
type-rush/game-gateway:ack-amd64
type-rush/room-server:ack-amd64
type-rush/db-migrate:ack-amd64
```

The Dockerfile is architecture-neutral. Change `PLATFORM` if the ACK worker
nodes use ARM64.

To build, tag and push directly to an authenticated Alibaba Cloud Container
Registry namespace:

```bash
make push \
  IMAGE_PREFIX=registry.example.com/your-namespace \
  IMAGE_TAG=v0.1.0 \
  PLATFORM=linux/amd64
```

## Local integration

```bash
make images IMAGE_PREFIX=type-rush IMAGE_TAG=local PLATFORM=linux/arm64
docker compose -f compose.yaml up --no-build -d
```

Use `PLATFORM=linux/amd64` instead on an x86 development machine.

The development compose file deliberately uses weak local-only secrets and an
8-character password minimum. Production defaults to 15 characters and
requires HTTPS cookies.

With the stack running, the end-to-end smoke test registers two players,
matches them, scores a word and reconnects one player to the original room:

```bash
node tests/e2e.mjs
```

## Public API

```text
POST   /v1/auth/register
POST   /v1/auth/login
POST   /v1/auth/logout
GET    /v1/auth/me

POST   /v1/matchmaking/tickets
GET    /v1/matchmaking/tickets/{ticketId}
DELETE /v1/matchmaking/tickets/{ticketId}
GET    /v1/matchmaking/tickets/{ticketId}/events

GET    /v1/connect?token={joinToken}   # WebSocket
```

Registration body:

```json
{
  "username": "player_one",
  "password": "a sufficiently long passphrase",
  "displayName": "Player One"
}
```

Matchmaking body:

```json
{
  "region": "cn-east",
  "mode": "classic",
  "difficulty": "normal"
}
```

The SSE ticket event changes from `waiting` to `matched`. A matched ticket
contains the public WebSocket endpoint and a room-scoped join token.

## Room WebSocket protocol

Client messages:

```json
{"type":"ready"}
{"type":"key","seq":1,"key":"a"}
{"type":"key","seq":2,"key":"Backspace"}
{"type":"ping"}
```

The server sends `hello`, `snapshot`, `pong` and `error` messages. A snapshot
contains the authoritative clock, scores, input state and deterministic word
schedules for both seats. Reconnecting with the same still-valid join token
replaces the old socket and receives a fresh snapshot.

## Required production configuration

All services should receive structured environment variables through ACK
Secrets or an external secret manager.

| Variable | Used by | Notes |
| --- | --- | --- |
| `DATABASE_URL` | platform, match, migrate | PostgreSQL connection URL |
| `REDIS_URL` | platform, match, gateway, room | Redis connection URL |
| `INTERNAL_SERVICE_TOKEN` | match, gateway, room | Random internal API secret |
| `JOIN_TOKEN_SECRET` | match, gateway, room | At least 32 random bytes; keep consistent |
| `PUBLIC_GAME_WS_URL` | match | Public `wss://` gateway endpoint |
| `ADVERTISE_ADDRESS` | room | Pod-reachable URL, normally built from the Pod IP |
| `ALLOWED_ORIGINS` | platform, match | Browser origins allowed to send credentials |
| `ALLOWED_WS_ORIGINS` | gateway | Host patterns allowed for WebSocket upgrades |

Keep platform and match endpoints on the same browser origin when practical so
the HttpOnly session cookie remains simple. Set `COOKIE_SECURE=true` in ACK.
Optional tuning variables include `SESSION_TTL`, `JOIN_TOKEN_TTL`,
`ROOM_ROUTE_TTL`, `ROOM_CAPACITY`, `DRAIN_TIMEOUT`, `PASSWORD_MIN_LENGTH`,
`SESSION_COOKIE_NAME`, `SHARD_ID` and `WORD_BANK_PATH`.

## ACK operational contract

- Run `db-migrate` as a Job before starting or upgrading the APIs.
- Expose only platform, match and game gateway services publicly.
- Keep Room Server and its internal endpoints cluster-private.
- Use `/healthz` for liveness and `/readyz` for readiness.
- Set Room Server `terminationGracePeriodSeconds` longer than
  `DRAIN_TIMEOUT`; it stops taking new rooms after SIGTERM and waits for active
  matches before exiting.
- Scale Room Servers from active room or connection metrics, with enough idle
  capacity for allocations.
- The room route lives in Redis. Any Game Gateway replica can therefore route a
  reconnect to the original Room Server Pod.
- A Room Server process or node crash aborts its in-memory matches. Player
  disconnects and voluntary Pod termination are recoverable.
