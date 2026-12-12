// Package server exposes backgammon games over HTTP and WebSockets. It keeps
// games in memory; see docs/protocol.md for the API every front end uses.
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/GarrettBeatty/backgammon/engine"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Config controls a Server.
type Config struct {
	// AllowedOrigins lists browser origins (host patterns such as
	// "example.com" or "localhost:5173") allowed to call the API and open
	// WebSockets. "*" allows any origin. Same-origin requests are always allowed.
	AllowedOrigins []string
	// BotDelay is the pause before each computer move. Defaults to 700ms.
	BotDelay time.Duration
	// IdleTimeout removes games with no activity for this long. Defaults to 24h.
	IdleTimeout time.Duration
	// DisconnectAfter closes connections to games with no activity for this
	// long, so a forgotten browser tab does not keep the server running (and
	// billed). Players reconnect with their token. Defaults to 10 minutes.
	DisconnectAfter time.Duration
	// NewRoller supplies dice for each new game. Defaults to random dice.
	NewRoller func() engine.Roller
	Logger    *slog.Logger
}

// Server holds all live games.
type Server struct {
	cfg   Config
	mu    sync.Mutex
	rooms map[string]*Room
	mux   *http.ServeMux
}

// New returns a Server ready to serve HTTP.
func New(cfg Config) *Server {
	if cfg.BotDelay == 0 {
		cfg.BotDelay = 700 * time.Millisecond
	}
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = 24 * time.Hour
	}
	if cfg.DisconnectAfter == 0 {
		cfg.DisconnectAfter = 10 * time.Minute
	}
	if cfg.NewRoller == nil {
		cfg.NewRoller = func() engine.Roller { return engine.RandomRoller(nil) }
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	s := &Server{cfg: cfg, rooms: make(map[string]*Room), mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok"))
	})
	s.mux.HandleFunc("POST /api/games", s.createGame)
	s.mux.HandleFunc("POST /api/games/{id}/join", s.joinGame)
	s.mux.HandleFunc("GET /api/games/{id}", s.getGame)
	s.mux.HandleFunc("GET /api/games/{id}/ws", s.connect)
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.cors(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// RunJanitor removes idle games until ctx is done.
func (s *Server) RunJanitor(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sweep(time.Now())
		}
	}
}

func (s *Server) sweep(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range s.rooms {
		idle := now.Sub(r.idleSince())
		switch {
		case idle > s.cfg.IdleTimeout:
			r.close()
			delete(s.rooms, id)
		case idle > s.cfg.DisconnectAfter:
			r.disconnectAll()
		}
	}
}

func (s *Server) room(id string) *Room {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rooms[id]
}

func (s *Server) createGame(w http.ResponseWriter, r *http.Request) {
	var req CreateGameRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.Mode != ModePvP && req.Mode != ModeBot {
		writeError(w, http.StatusBadRequest, `mode must be "pvp" or "bot"`)
		return
	}
	cube := req.Cube == nil || *req.Cube
	id := randomID(6)
	room := newRoom(id, req.Mode, cube, s.cfg.NewRoller(), s.cfg.BotDelay)
	token := randomID(16)
	player, _ := room.seat(token)

	s.mu.Lock()
	s.rooms[id] = room
	s.mu.Unlock()

	s.cfg.Logger.Info("game created", "id", id, "mode", req.Mode)
	writeJSON(w, http.StatusCreated, SeatResponse{GameID: id, Player: player, Token: token})
}

func (s *Server) joinGame(w http.ResponseWriter, r *http.Request) {
	room := s.room(r.PathValue("id"))
	if room == nil {
		writeError(w, http.StatusNotFound, "game not found")
		return
	}
	token := randomID(16)
	player, err := room.seat(token)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, SeatResponse{GameID: room.ID, Player: player, Token: token})
}

func (s *Server) getGame(w http.ResponseWriter, r *http.Request) {
	room := s.room(r.PathValue("id"))
	if room == nil {
		writeError(w, http.StatusNotFound, "game not found")
		return
	}
	writeJSON(w, http.StatusOK, room.State(room.playerFor(bearer(r))))
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	room := s.room(r.PathValue("id"))
	if room == nil {
		writeError(w, http.StatusNotFound, "game not found")
		return
	}
	// Browsers cannot set headers on WebSocket requests, so the token may
	// also come from the query string. Without a valid token you spectate.
	token := r.URL.Query().Get("token")
	if token == "" {
		token = bearer(r)
	}
	player := room.playerFor(token)

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.originPatterns()})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(16 << 10)

	c := &client{player: player, send: make(chan ServerMessage, 32)}
	room.addClient(c)
	defer room.removeClient(c)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Writer: sends queued messages until the room drops the client.
	go func() {
		defer cancel()
		for m := range c.send {
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			err := wsjson.Write(wctx, conn, m)
			wcancel()
			if err != nil {
				return
			}
		}
		conn.Close(websocket.StatusGoingAway, "closed by server; reconnect to continue")
	}()

	// Reader: applies each action and reports errors back to this client only.
	for {
		var msg ClientMessage
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			return
		}
		if err := room.handle(player, msg); err != nil {
			room.mu.Lock()
			if _, ok := room.clients[c]; ok {
				room.sendLocked(c, ServerMessage{Type: "error", Error: err.Error()})
			}
			room.mu.Unlock()
		}
	}
}

func (s *Server) originPatterns() []string {
	for _, o := range s.cfg.AllowedOrigins {
		if o == "*" {
			return []string{"*"}
		}
	}
	return s.cfg.AllowedOrigins
}

func (s *Server) cors(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return
	}
	host := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
	for _, o := range s.cfg.AllowedOrigins {
		if o == "*" || o == host {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Add("Vary", "Origin")
			return
		}
	}
}

func bearer(r *http.Request) string {
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return t
	}
	return ""
}

func randomID(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(errors.New("crypto/rand failed: " + err.Error()))
	}
	return hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, ErrorResponse{Error: msg})
}
