package engine

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
)

// fixed returns a Roller that yields the given values in order.
func fixed(vals ...int) Roller {
	i := 0
	return func() int {
		v := vals[i%len(vals)]
		i++
		return v
	}
}

func playStrings(plays []Play) []string {
	out := make([]string, len(plays))
	for i, p := range plays {
		out[i] = p.String()
	}
	return out
}

func countCheckers(b Board, p Player) int {
	n := 0
	for _, c := range b.Checkers[p] {
		n += c
	}
	return n
}

func TestStartingPosition(t *testing.T) {
	b := NewBoard()
	for _, p := range []Player{White, Black} {
		if got := b.Pips(p); got != 167 {
			t.Errorf("%v pips = %d, want 167", p, got)
		}
		if got := countCheckers(b, p); got != 15 {
			t.Errorf("%v checkers = %d, want 15", p, got)
		}
	}
}

func TestOpeningRoll(t *testing.T) {
	// White rolls 3, Black rolls 3 (tie, reroll), then White 1, Black 4.
	g := NewGame(fixed(3, 3, 1, 4), true)
	if g.Turn != Black || g.Dice != [2]int{1, 4} || g.Phase != PhaseMoving {
		t.Fatalf("got turn %v dice %v phase %v", g.Turn, g.Dice, g.Phase)
	}
}

func TestOpening31IncludesMakingFivePoint(t *testing.T) {
	b := NewBoard()
	plays := b.LegalPlays(White, 3, 1)
	want := b.ApplyPlay(White, Play{{From: 8, To: 5, Die: 3}, {From: 6, To: 5, Die: 1}})
	found := false
	for _, p := range plays {
		if len(p) != 2 {
			t.Fatalf("play %v uses %d dice, want 2", p, len(p))
		}
		if b.ApplyPlay(White, p) == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("8/5 6/5 not among legal plays: %v", playStrings(plays))
	}
}

func TestDoublesUseFourMoves(t *testing.T) {
	b := NewBoard()
	for _, p := range b.LegalPlays(White, 6, 6) {
		if len(p) != 4 {
			t.Fatalf("play %v has %d moves, want 4", p, len(p))
		}
	}
}

func TestPlaysAreDeduplicated(t *testing.T) {
	b := NewBoard()
	plays := b.LegalPlays(White, 6, 5)
	seen := map[Board]bool{}
	for _, p := range plays {
		after := b.ApplyPlay(White, p)
		if seen[after] {
			t.Fatalf("duplicate resulting position for %v", p)
		}
		seen[after] = true
	}
}

func TestMustEnterFromBar(t *testing.T) {
	var b Board
	b.Checkers[White][Bar] = 1
	b.Checkers[White][6] = 14
	// Entering uses White's points 19..24. Block all but 20 (the 5).
	for _, wp := range []int{24, 23, 22, 21, 19} {
		b.Checkers[Black][OpponentPoint(wp)] = 2
	}
	b.Checkers[Black][12] = 5
	plays := b.LegalPlays(White, 3, 5)
	if len(plays) == 0 {
		t.Fatal("no plays")
	}
	for _, p := range plays {
		if len(p) != 2 || p[0].From != Bar || p[0].To != 20 {
			t.Fatalf("must enter with the 5 then play the 3, got %v", p)
		}
	}
	// Fully blocked entry: no moves at all, even though the 6-point could move.
	b.Checkers[Black][OpponentPoint(20)] = 2
	b.Checkers[Black][12] = 3
	plays = b.LegalPlays(White, 3, 5)
	if len(plays) != 1 || len(plays[0]) != 0 {
		t.Fatalf("expected one empty play, got %v", playStrings(plays))
	}
}

func TestHitSendsToBar(t *testing.T) {
	var b Board
	b.Checkers[White][10] = 15
	b.Checkers[Black][OpponentPoint(7)] = 1
	b.Checkers[Black][24] = 14
	after := b.ApplyPlay(White, Play{{From: 10, To: 7, Die: 3}})
	if after.Checkers[Black][Bar] != 1 || after.Checkers[Black][OpponentPoint(7)] != 0 {
		t.Fatalf("blot not hit: %+v", after.Checkers[Black])
	}
}

func TestMustUseLargerDie(t *testing.T) {
	// Only the checker on 13 can move (the rest sit on the 1-point and cannot
	// bear off). With 6-2, either die can be played but not both, because both
	// routes end on the blocked 5-point. The 6 must be used.
	var b Board
	b.Checkers[White][13] = 1
	b.Checkers[White][1] = 14
	b.Checkers[Black][OpponentPoint(5)] = 2
	b.Checkers[Black][OpponentPoint(24)] = 13
	plays := b.LegalPlays(White, 6, 2)
	if len(plays) != 1 || plays[0].String() != "13/7" {
		t.Fatalf("want only 13/7, got %v", playStrings(plays))
	}
}

func TestBearingOff(t *testing.T) {
	var b Board
	b.Checkers[White][3] = 1
	b.Checkers[White][1] = 1
	b.Checkers[White][Off] = 13
	b.Checkers[Black][24] = 15
	plays := b.LegalPlays(White, 6, 5)
	if len(plays) != 1 {
		t.Fatalf("got %v", playStrings(plays))
	}
	after := b.ApplyPlay(White, plays[0])
	if after.BorneOff(White) != 15 {
		t.Fatalf("expected all off, got %d", after.BorneOff(White))
	}
	// Cannot bear off with a checker outside home.
	b.Checkers[White][7] = 1
	b.Checkers[White][Off] = 12
	if _, ok := b.destination(White, 3, 6); ok {
		t.Fatal("bore off while a checker is outside home")
	}
	// Higher checker present: a 6 cannot bear off from the 3 point.
	b.Checkers[White][7] = 0
	b.Checkers[White][5] = 1
	if _, ok := b.destination(White, 3, 6); ok {
		t.Fatal("bore off from 3 with a 6 while a checker is on 5")
	}
	if to, ok := b.destination(White, 5, 6); !ok || to != Off {
		t.Fatal("should bear off highest checker with larger die")
	}
}

func TestGamePlayValidation(t *testing.T) {
	g := NewGame(fixed(3, 1), false) // White opens with 3-1
	if g.Turn != White {
		t.Fatalf("turn = %v", g.Turn)
	}
	if err := g.Play(Black, Play{}); !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("got %v", err)
	}
	if err := g.Play(White, Play{{From: 8, To: 5, Die: 3}}); !errors.Is(err, ErrIllegalPlay) {
		t.Fatalf("half a play should be rejected, got %v", err)
	}
	if err := g.Play(White, Play{{From: 8, To: 4, Die: 4}}); !errors.Is(err, ErrIllegalPlay) {
		t.Fatalf("wrong die should be rejected, got %v", err)
	}
	// Moves in either order are accepted.
	if err := g.Play(White, Play{{From: 6, To: 5, Die: 1}, {From: 8, To: 5, Die: 3}}); err != nil {
		t.Fatal(err)
	}
	if g.Turn != Black || g.Phase != PhaseRolling {
		t.Fatalf("turn %v phase %v", g.Turn, g.Phase)
	}
	if err := g.Roll(White); !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("got %v", err)
	}
	if err := g.Roll(Black); err != nil {
		t.Fatal(err)
	}
	if g.Phase != PhaseMoving {
		t.Fatalf("phase %v", g.Phase)
	}
}

func TestCube(t *testing.T) {
	g := NewGame(fixed(3, 1), true)
	if err := g.Play(White, Play{{From: 8, To: 5, Die: 3}, {From: 6, To: 5, Die: 1}}); err != nil {
		t.Fatal(err)
	}
	if g.CanDouble(White) {
		t.Fatal("white cannot double on black's turn")
	}
	if err := g.OfferDouble(Black); err != nil {
		t.Fatal(err)
	}
	if err := g.AcceptDouble(Black); !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("offerer cannot accept, got %v", err)
	}
	if err := g.AcceptDouble(White); err != nil {
		t.Fatal(err)
	}
	if g.Cube != (Cube{Value: 2, Owner: White}) || g.Phase != PhaseRolling || g.Turn != Black {
		t.Fatalf("cube %+v phase %v turn %v", g.Cube, g.Phase, g.Turn)
	}
	if g.CanDouble(Black) {
		t.Fatal("black no longer owns the cube")
	}
	if err := g.Roll(Black); err != nil {
		t.Fatal(err)
	}
	bot := Bot{}
	if err := g.Play(Black, bot.ChoosePlay(g.Board, Black, g.LegalPlays())); err != nil {
		t.Fatal(err)
	}
	if err := g.OfferDouble(White); err != nil {
		t.Fatal(err)
	}
	if err := g.DeclineDouble(Black); err != nil {
		t.Fatal(err)
	}
	want := Result{Winner: White, Kind: WinDrop, Points: 2}
	if g.Phase != PhaseOver || *g.Result != want {
		t.Fatalf("result %+v", g.Result)
	}
}

func TestWinKinds(t *testing.T) {
	cases := []struct {
		name  string
		setup func(b *Board)
		want  WinKind
	}{
		{"single", func(b *Board) { b.Checkers[Black][Off] = 1; b.Checkers[Black][3] = 14 }, WinSingle},
		{"gammon", func(b *Board) { b.Checkers[Black][10] = 15 }, WinGammon},
		{"backgammon", func(b *Board) { b.Checkers[Black][10] = 14; b.Checkers[Black][20] = 1 }, WinBackgammon},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := NewGame(fixed(2, 1), false)
			g.Board = Board{}
			g.Board.Checkers[White][1] = 1
			g.Board.Checkers[White][Off] = 14
			tc.setup(&g.Board)
			g.setDice(2, 1)
			if err := g.Play(White, g.LegalPlays()[0]); err != nil {
				t.Fatal(err)
			}
			if g.Result == nil || g.Result.Kind != tc.want || g.Result.Winner != White {
				t.Fatalf("result %+v, want %v", g.Result, tc.want)
			}
		})
	}
}

// TestBotSelfPlay plays many full games between bots and checks invariants.
func TestBotSelfPlay(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	bot := Bot{}
	for game := range 200 {
		g := NewGame(RandomRoller(r), true)
		for turns := 0; g.Phase != PhaseOver; turns++ {
			if turns > 2000 {
				t.Fatalf("game %d did not finish", game)
			}
			switch g.Phase {
			case PhaseRolling:
				if g.CanDouble(g.Turn) && bot.WantsDouble(g.Board, g.Turn) {
					must(t, g.OfferDouble(g.Turn))
				} else {
					must(t, g.Roll(g.Turn))
				}
			case PhaseDoubleOffered:
				taker := g.Turn.Opponent()
				if bot.TakesDouble(g.Board, taker) {
					must(t, g.AcceptDouble(taker))
				} else {
					must(t, g.DeclineDouble(taker))
				}
			case PhaseMoving:
				plays := g.LegalPlays()
				must(t, g.Play(g.Turn, bot.ChoosePlay(g.Board, g.Turn, plays)))
			}
			for _, p := range []Player{White, Black} {
				if n := countCheckers(g.Board, p); n != 15 {
					t.Fatalf("game %d: %v has %d checkers", game, p, n)
				}
				if slices.Min(g.Board.Checkers[p][:]) < 0 {
					t.Fatalf("game %d: negative count", game)
				}
			}
		}
		if g.Result == nil || g.Result.Points < 1 {
			t.Fatalf("game %d: bad result %+v", game, g.Result)
		}
	}
}

func TestJSONRoundTrip(t *testing.T) {
	g := NewGame(fixed(3, 1), true)
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	var back Game
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	back.SetRoller(fixed(1, 2))
	if back.Board != g.Board || back.Turn != g.Turn || back.Cube != g.Cube || back.Phase != g.Phase {
		t.Fatalf("round trip mismatch: %s", data)
	}
	if len(back.LegalPlays()) != len(g.LegalPlays()) {
		t.Fatal("legal plays differ after round trip")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
