package server

import "github.com/GarrettBeatty/backgammon/engine"

// This file defines every message that crosses the wire. Any front end (web,
// iOS, Android) only needs these types. See docs/protocol.md.

// Mode is the kind of opponent in a game.
type Mode string

const (
	ModePvP Mode = "pvp" // two people online
	ModeBot Mode = "bot" // one person against the computer
)

// CreateGameRequest is the body of POST /api/games.
type CreateGameRequest struct {
	Mode Mode `json:"mode"`
	// Cube enables the doubling cube. Defaults to true when omitted.
	Cube *bool `json:"cube,omitempty"`
}

// SeatResponse is returned when a player creates or joins a game. The token
// identifies that player for the WebSocket connection and must be kept secret.
type SeatResponse struct {
	GameID string        `json:"game_id"`
	Player engine.Player `json:"player"`
	Token  string        `json:"token"`
}

// ErrorResponse is the body of any non-2xx HTTP response.
type ErrorResponse struct {
	Error string `json:"error"`
}

// ClientMessage is sent by a client over the WebSocket.
type ClientMessage struct {
	// Type is one of: roll, play, double, take, drop, resign.
	Type string `json:"type"`
	// Moves is used with "play". It may be empty when no move is possible.
	Moves engine.Play `json:"moves,omitempty"`
}

// ServerMessage is sent by the server over the WebSocket.
type ServerMessage struct {
	// Type is "state" or "error".
	Type string `json:"type"`

	// For "state": the full game snapshot for this viewer.
	State *GameState `json:"state,omitempty"`

	// For "error": a human-readable reason the last action was rejected.
	Error string `json:"error,omitempty"`
}

// GameState is everything a client needs to draw the game. It is sent after
// every change, so clients never have to track state on their own.
type GameState struct {
	GameID string       `json:"game_id"`
	Mode   Mode         `json:"mode"`
	Game   *engine.Game `json:"game"`
	// You is the viewer's seat, or "none" for a spectator.
	You engine.Player `json:"you"`
	// Seated reports which seats have a player in them.
	Seated map[engine.Player]bool `json:"seated"`
	// Connected reports which seats currently have an open connection.
	Connected map[engine.Player]bool `json:"connected"`
	// LegalPlays is set only for the viewer whose turn it is to move.
	LegalPlays []engine.Play `json:"legal_plays,omitempty"`
	// CanDouble is true when the viewer may offer a double now.
	CanDouble bool `json:"can_double"`
	// LastPlay is the most recent play, so clients can animate it.
	LastPlay *LastPlay `json:"last_play,omitempty"`
}

// LastPlay records who made the most recent play and what it was.
type LastPlay struct {
	Player engine.Player `json:"player"`
	Moves  engine.Play   `json:"moves"`
}
