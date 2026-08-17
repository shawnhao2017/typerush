package protocol

import "time"

const (
	Version               = "1.0"
	MaxClientMessageBytes = 64 << 10
	MaxServerMessageBytes = 1 << 20
)

type Assignment struct {
	MatchID         string    `json:"matchId"`
	RoomID          string    `json:"roomId"`
	Endpoint        string    `json:"endpoint"`
	JoinToken       string    `json:"joinToken"`
	ExpiresAt       time.Time `json:"expiresAt"`
	ProtocolVersion string    `json:"protocolVersion"`
	Mode            string    `json:"mode,omitempty"`
}

type Ticket struct {
	ID         string      `json:"id"`
	PlayerID   string      `json:"playerId"`
	Region     string      `json:"region"`
	Mode       string      `json:"mode"`
	Difficulty string      `json:"difficulty"`
	Status     string      `json:"status"`
	CreatedAt  time.Time   `json:"createdAt"`
	Assignment *Assignment `json:"assignment,omitempty"`
}

type RoomRoute struct {
	RoomID          string    `json:"roomId"`
	MatchID         string    `json:"matchId"`
	ShardID         string    `json:"shardId"`
	InternalAddress string    `json:"internalAddress"`
	Status          string    `json:"status"`
	ExpiresAt       time.Time `json:"expiresAt"`
}

type CreateRoomRequest struct {
	MatchID         string       `json:"matchId"`
	DurationSeconds int          `json:"durationSeconds"`
	Difficulty      string       `json:"difficulty"`
	Players         []RoomPlayer `json:"players"`
}

type RoomPlayer struct {
	PlayerID    string `json:"playerId"`
	DisplayName string `json:"displayName"`
	Seat        int    `json:"seat"`
	IsBot       bool   `json:"isBot,omitempty"`
}

type CreateRoomResponse struct {
	RoomID          string `json:"roomId"`
	ShardID         string `json:"shardId"`
	InternalAddress string `json:"internalAddress"`
}

type MatchResult struct {
	MatchID    string         `json:"matchId"`
	RoomID     string         `json:"roomId"`
	Reason     string         `json:"reason"`
	FinishedAt time.Time      `json:"finishedAt"`
	Players    []PlayerResult `json:"players"`
}

type PlayerResult struct {
	PlayerID string `json:"playerId"`
	Seat     int    `json:"seat"`
	Score    int    `json:"score"`
	Outcome  string `json:"outcome"`
}
