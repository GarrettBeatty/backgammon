package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/GarrettBeatty/backgammon/engine"
)

// client is one open connection watching a room.
type client struct {
	player engine.Player // engine.NoPlayer for spectators
	send   chan ServerMessage
}

// Room is one game and the people connected to it.
type Room struct {
	ID   string
	Mode Mode

	mu       sync.Mutex
	game     *engine.Game
	tokens   [2]string // seat tokens; empty if seat is free
	clients  map[*client]struct{}
	lastPlay *LastPlay
	touched  time.Time
	bot      engine.Bot
	botDelay time.Duration
	botTimer *time.Timer
	closed   bool
}

func newRoom(id string, mode Mode, cube bool, roll engine.Roller, botDelay time.Duration) *Room {
	r := &Room{
		ID:       id,
		Mode:     mode,
		game:     engine.NewGame(roll, cube),
		clients:  make(map[*client]struct{}),
		touched:  time.Now(),
		botDelay: botDelay,
	}
	return r
}

// botSeat is the computer's seat in bot games.
const botSeat = engine.Black

// seat assigns token to the first free seat and returns it.
func (r *Room) seat(token string) (engine.Player, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range []engine.Player{engine.White, engine.Black} {
		if r.Mode == ModeBot && p == botSeat {
			continue
		}
		if r.tokens[p] == "" {
			r.tokens[p] = token
			r.touched = time.Now()
			r.broadcastLocked()
			return p, nil
		}
	}
	return engine.NoPlayer, errors.New("game is full")
}

// playerFor returns the seat that owns token, or NoPlayer.
func (r *Room) playerFor(token string) engine.Player {
	r.mu.Lock()
	defer r.mu.Unlock()
	for p, t := range r.tokens {
		if token != "" && t == token {
			return engine.Player(p)
		}
	}
	return engine.NoPlayer
}

func (r *Room) addClient(c *client) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clients[c] = struct{}{}
	r.broadcastLocked()
	r.scheduleBotLocked()
}

func (r *Room) removeClient(c *client) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.clients, c)
	r.broadcastLocked()
}

// handle applies one client action.
func (r *Room) handle(p engine.Player, msg ClientMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p == engine.NoPlayer {
		return errors.New("spectators cannot act")
	}
	if r.Mode == ModePvP && (r.tokens[engine.White] == "" || r.tokens[engine.Black] == "") {
		return errors.New("waiting for an opponent to join")
	}
	if err := r.actLocked(p, msg); err != nil {
		return err
	}
	r.touched = time.Now()
	r.broadcastLocked()
	r.scheduleBotLocked()
	return nil
}

func (r *Room) actLocked(p engine.Player, msg ClientMessage) error {
	g := r.game
	switch msg.Type {
	case "roll":
		if err := g.Roll(p); err != nil {
			return err
		}
		r.autoPassLocked()
	case "play":
		if err := g.Play(p, msg.Moves); err != nil {
			return err
		}
		r.lastPlay = &LastPlay{Player: p, Moves: msg.Moves}
	case "double":
		return g.OfferDouble(p)
	case "take":
		return g.AcceptDouble(p)
	case "drop":
		return g.DeclineDouble(p)
	case "resign":
		return g.Resign(p)
	default:
		return fmt.Errorf("unknown message type %q", msg.Type)
	}
	return nil
}

// autoPassLocked ends the turn when the roll leaves no legal move, so players
// do not have to send an empty play.
func (r *Room) autoPassLocked() {
	g := r.game
	if g.Phase != engine.PhaseMoving {
		return
	}
	plays := g.LegalPlays()
	if len(plays) == 1 && len(plays[0]) == 0 {
		p := g.Turn
		_ = g.Play(p, engine.Play{})
		r.lastPlay = &LastPlay{Player: p, Moves: engine.Play{}}
	}
}

// botToActLocked reports whether the computer must make the next decision.
func (r *Room) botToActLocked() bool {
	if r.Mode != ModeBot || r.closed {
		return false
	}
	switch r.game.Phase {
	case engine.PhaseRolling, engine.PhaseMoving:
		return r.game.Turn == botSeat
	case engine.PhaseDoubleOffered:
		return r.game.Turn.Opponent() == botSeat
	}
	return false
}

// scheduleBotLocked makes the computer take its next step after a short
// pause, so clients can show each step.
func (r *Room) scheduleBotLocked() {
	if r.botTimer != nil || !r.botToActLocked() {
		return
	}
	r.botTimer = time.AfterFunc(r.botDelay, r.botStep)
}

func (r *Room) botStep() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.botTimer = nil
	if !r.botToActLocked() {
		return
	}
	g := r.game
	var msg ClientMessage
	switch g.Phase {
	case engine.PhaseRolling:
		msg.Type = "roll"
		if g.CanDouble(botSeat) && r.bot.WantsDouble(g.Board, botSeat) {
			msg.Type = "double"
		}
	case engine.PhaseMoving:
		msg = ClientMessage{Type: "play", Moves: r.bot.ChoosePlay(g.Board, botSeat, g.LegalPlays())}
	case engine.PhaseDoubleOffered:
		msg.Type = "drop"
		if r.bot.TakesDouble(g.Board, botSeat) {
			msg.Type = "take"
		}
	}
	if err := r.actLocked(botSeat, msg); err != nil {
		// The bot only picks legal actions; this would be an engine bug.
		r.sendAllLocked(ServerMessage{Type: "error", Error: "computer player error: " + err.Error()})
		return
	}
	r.touched = time.Now()
	r.broadcastLocked()
	r.scheduleBotLocked()
}

// stateForLocked builds the snapshot a given viewer sees.
func (r *Room) stateForLocked(viewer engine.Player) *GameState {
	g := r.game
	// Copy the game so the snapshot can be encoded after the lock is released.
	snapshot := *g
	s := &GameState{
		GameID:    r.ID,
		Mode:      r.Mode,
		Game:      &snapshot,
		You:       viewer,
		Seated:    map[engine.Player]bool{},
		Connected: map[engine.Player]bool{},
		LastPlay:  r.lastPlay,
		CanDouble: viewer != engine.NoPlayer && g.CanDouble(viewer),
	}
	for _, p := range []engine.Player{engine.White, engine.Black} {
		s.Seated[p] = r.tokens[p] != "" || (r.Mode == ModeBot && p == botSeat)
		s.Connected[p] = r.Mode == ModeBot && p == botSeat
	}
	for c := range r.clients {
		if c.player != engine.NoPlayer {
			s.Connected[c.player] = true
		}
	}
	if viewer != engine.NoPlayer && g.Phase == engine.PhaseMoving && g.Turn == viewer {
		s.LegalPlays = g.LegalPlays()
	}
	return s
}

// State returns a snapshot for viewer.
func (r *Room) State(viewer engine.Player) *GameState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stateForLocked(viewer)
}

func (r *Room) broadcastLocked() {
	for c := range r.clients {
		r.sendLocked(c, ServerMessage{Type: "state", State: r.stateForLocked(c.player)})
	}
}

func (r *Room) sendAllLocked(m ServerMessage) {
	for c := range r.clients {
		r.sendLocked(c, m)
	}
}

// sendLocked queues m for c, dropping the client if it has fallen too far
// behind rather than blocking the room.
func (r *Room) sendLocked(c *client, m ServerMessage) {
	select {
	case c.send <- m:
	default:
		delete(r.clients, c)
		close(c.send)
	}
}

// idleSince reports when the room last changed.
func (r *Room) idleSince() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.touched
}

func (r *Room) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.botTimer != nil {
		r.botTimer.Stop()
	}
	r.disconnectAllLocked()
}

// disconnectAll closes every connection but keeps the game for reconnecting.
func (r *Room) disconnectAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.disconnectAllLocked()
}

func (r *Room) disconnectAllLocked() {
	for c := range r.clients {
		delete(r.clients, c)
		close(c.send)
	}
}

// waitIdle is a test helper that blocks until no bot step is pending.
func (r *Room) waitIdle(ctx context.Context) error {
	for {
		r.mu.Lock()
		pending := r.botTimer != nil
		r.mu.Unlock()
		if !pending {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}
