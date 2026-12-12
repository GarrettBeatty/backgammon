package server

import (
	"bytes"
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GarrettBeatty/backgammon/engine"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	var seed uint64
	s := New(Config{
		BotDelay: time.Millisecond,
		NewRoller: func() engine.Roller {
			seed++
			return engine.RandomRoller(rand.New(rand.NewPCG(seed, 7)))
		},
	})
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return s, ts
}

func post(t *testing.T, url, body string) (*http.Response, SeatResponse) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var seat SeatResponse
	json.NewDecoder(resp.Body).Decode(&seat)
	return resp, seat
}

func dial(t *testing.T, ts *httptest.Server, id, token string) *websocket.Conn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/games/" + id + "/ws?token=" + token
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func read(t *testing.T, c *websocket.Conn) ServerMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var m ServerMessage
	if err := wsjson.Read(ctx, c, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func send(t *testing.T, c *websocket.Conn, m ClientMessage) {
	t.Helper()
	if err := wsjson.Write(context.Background(), c, m); err != nil {
		t.Fatal(err)
	}
}

// readUntil reads messages until one satisfies ok.
func readUntil(t *testing.T, c *websocket.Conn, ok func(ServerMessage) bool) ServerMessage {
	t.Helper()
	for range 1000 {
		if m := read(t, c); ok(m) {
			return m
		}
	}
	t.Fatal("condition never met")
	return ServerMessage{}
}

func TestCreateGameValidation(t *testing.T) {
	_, ts := newTestServer(t)
	resp, _ := post(t, ts.URL+"/api/games", `{"mode":"chess"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d", resp.StatusCode)
	}
	resp, _ = post(t, ts.URL+"/api/games/nope/join", ``)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

// TestBotGame plays a whole game against the computer through the WebSocket,
// always choosing the first legal play and never doubling.
func TestBotGame(t *testing.T) {
	_, ts := newTestServer(t)
	resp, seat := post(t, ts.URL+"/api/games", `{"mode":"bot"}`)
	if resp.StatusCode != http.StatusCreated || seat.Player != engine.White || seat.Token == "" {
		t.Fatalf("create: %d %+v", resp.StatusCode, seat)
	}
	c := dial(t, ts, seat.GameID, seat.Token)
	for steps := 0; ; steps++ {
		if steps > 5000 {
			t.Fatal("game did not finish")
		}
		m := read(t, c)
		if m.Type == "error" {
			t.Fatalf("server error: %s", m.Error)
		}
		st := m.State
		if st.You != engine.White || !st.Seated[engine.Black] {
			t.Fatalf("bad seats: %+v", st)
		}
		g := st.Game
		if g.Phase == engine.PhaseOver {
			if g.Result == nil {
				t.Fatal("no result")
			}
			return
		}
		switch {
		case g.Phase == engine.PhaseRolling && g.Turn == engine.White:
			send(t, c, ClientMessage{Type: "roll"})
		case g.Phase == engine.PhaseMoving && g.Turn == engine.White:
			if len(st.LegalPlays) == 0 {
				t.Fatal("legal plays missing on our move")
			}
			send(t, c, ClientMessage{Type: "play", Moves: st.LegalPlays[0]})
		case g.Phase == engine.PhaseDoubleOffered && g.Turn == engine.Black:
			send(t, c, ClientMessage{Type: "take"})
		}
	}
}

func TestPvPGame(t *testing.T) {
	_, ts := newTestServer(t)
	_, a := post(t, ts.URL+"/api/games", `{"mode":"pvp","cube":false}`)
	ca := dial(t, ts, a.GameID, a.Token)
	read(t, ca) // initial state, opponent not seated

	// Acting before the opponent joins is rejected.
	send(t, ca, ClientMessage{Type: "resign"})
	if m := read(t, ca); m.Type != "error" || !strings.Contains(m.Error, "waiting") {
		t.Fatalf("got %+v", m)
	}

	resp, b := post(t, ts.URL+"/api/games/"+a.GameID+"/join", ``)
	if resp.StatusCode != http.StatusOK || b.Player != engine.Black {
		t.Fatalf("join: %d %+v", resp.StatusCode, b)
	}
	if resp, _ := post(t, ts.URL+"/api/games/"+a.GameID+"/join", ``); resp.StatusCode != http.StatusConflict {
		t.Fatalf("third player join: %d", resp.StatusCode)
	}
	cb := dial(t, ts, b.GameID, b.Token)

	// Both players see the same position and the opponent's connection.
	sa := readUntil(t, ca, func(m ServerMessage) bool { return m.State != nil && m.State.Connected[engine.Black] }).State
	sb := read(t, cb).State
	if sa.Game.Board != sb.Game.Board || sb.You != engine.Black {
		t.Fatal("players disagree on the board")
	}
	if sa.Game.CubeEnabled {
		t.Fatal("cube should be off")
	}

	mover, waiter := ca, cb
	moverState := sa
	if sa.Game.Turn == engine.Black {
		mover, waiter = cb, ca
		moverState = sb
	}
	// Only the player on turn gets legal plays.
	if len(moverState.LegalPlays) == 0 {
		t.Fatal("mover has no legal plays")
	}
	send(t, waiter, ClientMessage{Type: "roll"})
	if m := readUntil(t, waiter, func(m ServerMessage) bool { return m.Type == "error" }); m.Error == "" {
		t.Fatal("expected error for wrong-turn action")
	}
	send(t, mover, ClientMessage{Type: "play", Moves: moverState.LegalPlays[0]})
	after := readUntil(t, waiter, func(m ServerMessage) bool { return m.State != nil && m.State.LastPlay != nil }).State
	if after.Game.Turn == moverState.Game.Turn || after.Game.Phase != engine.PhaseRolling {
		t.Fatalf("turn did not pass: %+v", after.Game)
	}

	// The REST snapshot matches and spectators get no seat.
	r, err := http.Get(ts.URL + "/api/games/" + a.GameID)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var spec GameState
	json.NewDecoder(r.Body).Decode(&spec)
	if spec.You != engine.NoPlayer || spec.Game.Board != after.Game.Board {
		t.Fatalf("spectator view wrong: %+v", spec)
	}
}

func TestStateJSONShape(t *testing.T) {
	s, _ := newTestServer(t)
	room := newRoom("abc", ModeBot, true, s.cfg.NewRoller(), time.Hour)
	data, err := json.Marshal(room.State(engine.White))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"you":"white"`, `"seated":{"black":true,"white":false}`, `"phase":`, `"cube":{"value":1,"owner":"none"}`} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("missing %s in %s", want, data)
		}
	}
}

func TestSweepRemovesIdleGames(t *testing.T) {
	s, ts := newTestServer(t)
	_, seat := post(t, ts.URL+"/api/games", `{"mode":"pvp"}`)
	s.sweep(time.Now().Add(25 * time.Hour))
	if s.room(seat.GameID) != nil {
		t.Fatal("idle game not removed")
	}
}

func TestSweepDisconnectsIdleClients(t *testing.T) {
	s, ts := newTestServer(t)
	_, seat := post(t, ts.URL+"/api/games", `{"mode":"pvp"}`)
	c := dial(t, ts, seat.GameID, seat.Token)
	read(t, c)
	s.sweep(time.Now().Add(11 * time.Minute))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var m ServerMessage
	if err := wsjson.Read(ctx, c, &m); websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("expected going-away close, got %v", err)
	}
	if s.room(seat.GameID) == nil {
		t.Fatal("game should be kept for reconnecting")
	}
	// Reconnecting with the same token works.
	c2 := dial(t, ts, seat.GameID, seat.Token)
	if st := read(t, c2).State; st.You != engine.White {
		t.Fatalf("reconnected as %v", st.You)
	}
}
