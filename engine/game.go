package engine

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
)

// Phase is where a game is in its turn cycle.
type Phase string

const (
	// PhaseRolling: the player on turn may offer a double or roll.
	PhaseRolling Phase = "rolling"
	// PhaseMoving: dice are rolled and the player on turn must play them.
	PhaseMoving Phase = "moving"
	// PhaseDoubleOffered: the opponent of the player on turn must take or drop.
	PhaseDoubleOffered Phase = "double_offered"
	// PhaseOver: the game has finished.
	PhaseOver Phase = "over"
)

// WinKind describes how a game was won.
type WinKind string

const (
	WinSingle     WinKind = "single"
	WinGammon     WinKind = "gammon"
	WinBackgammon WinKind = "backgammon"
	WinDrop       WinKind = "dropped_double"
	WinResign     WinKind = "resigned"
)

// MaxCube is the highest value the doubling cube can reach.
const MaxCube = 64

// Cube is the doubling cube.
type Cube struct {
	Value int    `json:"value"`
	Owner Player `json:"owner"` // NoPlayer when centered
}

// Result is filled in when a game ends.
type Result struct {
	Winner Player  `json:"winner"`
	Kind   WinKind `json:"kind"`
	Points int     `json:"points"`
}

// Roller produces one die value from 1 to 6.
type Roller func() int

// RandomRoller returns a Roller backed by r, or by the global source if r is nil.
func RandomRoller(r *rand.Rand) Roller {
	if r == nil {
		return func() int { return rand.IntN(6) + 1 }
	}
	return func() int { return r.IntN(6) + 1 }
}

// Errors returned by Game methods.
var (
	ErrWrongPhase   = errors.New("action not allowed in this phase")
	ErrNotYourTurn  = errors.New("not your turn")
	ErrCannotDouble = errors.New("you may not double now")
	ErrIllegalPlay  = errors.New("illegal play")
)

// Game is one game of backgammon, including the doubling cube. It is not safe
// for concurrent use; callers serialize access.
type Game struct {
	Board  Board   `json:"board"`
	Turn   Player  `json:"turn"`
	Phase  Phase   `json:"phase"`
	Dice   [2]int  `json:"dice"`
	Cube   Cube    `json:"cube"`
	Result *Result `json:"result,omitempty"`
	// CubeEnabled turns the doubling cube on or off.
	CubeEnabled bool `json:"cube_enabled"`

	roll  Roller
	plays []Play // legal plays for the current dice, cached
}

// NewGame sets up a game and makes the opening roll: each player rolls one
// die, ties are rerolled, and the higher die moves first using both dice.
func NewGame(roll Roller, cubeEnabled bool) *Game {
	if roll == nil {
		roll = RandomRoller(nil)
	}
	g := &Game{
		Board:       NewBoard(),
		Cube:        Cube{Value: 1, Owner: NoPlayer},
		CubeEnabled: cubeEnabled,
		roll:        roll,
	}
	for {
		w, b := roll(), roll()
		if w == b {
			continue
		}
		g.Turn = White
		if b > w {
			g.Turn = Black
		}
		g.setDice(w, b)
		return g
	}
}

// SetRoller replaces the dice source, for example after loading a saved game.
func (g *Game) SetRoller(r Roller) { g.roll = r }

func (g *Game) setDice(d1, d2 int) {
	g.Dice = [2]int{d1, d2}
	g.Phase = PhaseMoving
	g.plays = g.Board.LegalPlays(g.Turn, d1, d2)
}

// LegalPlays returns the legal plays for the current dice. It is only
// meaningful in PhaseMoving.
func (g *Game) LegalPlays() []Play {
	if g.Phase != PhaseMoving {
		return nil
	}
	if g.plays == nil {
		g.plays = g.Board.LegalPlays(g.Turn, g.Dice[0], g.Dice[1])
	}
	return g.plays
}

// CanDouble reports whether p may offer a double right now.
func (g *Game) CanDouble(p Player) bool {
	return g.CubeEnabled && g.Phase == PhaseRolling && g.Turn == p &&
		g.Cube.Value < MaxCube && (g.Cube.Owner == NoPlayer || g.Cube.Owner == p)
}

// Roll rolls the dice for the player on turn.
func (g *Game) Roll(p Player) error {
	if g.Phase != PhaseRolling {
		return ErrWrongPhase
	}
	if g.Turn != p {
		return ErrNotYourTurn
	}
	g.setDice(g.roll(), g.roll())
	return nil
}

// Play makes p's moves for this turn. Moves may be given in any order the
// rules allow; the play must use as many dice as possible.
func (g *Game) Play(p Player, play Play) error {
	if g.Phase != PhaseMoving {
		return ErrWrongPhase
	}
	if g.Turn != p {
		return ErrNotYourTurn
	}
	after, err := g.check(play)
	if err != nil {
		return err
	}
	g.Board = after
	if g.Board.BorneOff(p) == CheckersPerPlayer {
		g.finish(p, g.winKind(p))
		return nil
	}
	g.Turn = p.Opponent()
	g.Phase = PhaseRolling
	g.Dice = [2]int{}
	g.plays = nil
	return nil
}

// check replays each move to validate it and returns the resulting board.
func (g *Game) check(play Play) (Board, error) {
	dice := []int{g.Dice[0], g.Dice[1]}
	if g.Dice[0] == g.Dice[1] {
		dice = append(dice, g.Dice[0], g.Dice[0])
	}
	b := g.Board
	for _, m := range play {
		i := slices.Index(dice, m.Die)
		if i < 0 {
			return Board{}, fmt.Errorf("%w: die %d not available", ErrIllegalPlay, m.Die)
		}
		to, ok := b.destination(g.Turn, m.From, m.Die)
		if !ok || to != m.To {
			return Board{}, fmt.Errorf("%w: cannot move %s", ErrIllegalPlay, m)
		}
		b.apply(g.Turn, m.From, to, m.Die)
		dice = slices.Delete(dice, i, i+1)
	}
	for _, legal := range g.LegalPlays() {
		if g.Board.ApplyPlay(g.Turn, legal) == b {
			return b, nil
		}
	}
	return Board{}, fmt.Errorf("%w: you must use as many dice as possible, and the larger die if only one can be played", ErrIllegalPlay)
}

// OfferDouble offers to double the stakes.
func (g *Game) OfferDouble(p Player) error {
	if !g.CanDouble(p) {
		return ErrCannotDouble
	}
	g.Phase = PhaseDoubleOffered
	return nil
}

// AcceptDouble takes the offered double; the taker then owns the cube.
func (g *Game) AcceptDouble(p Player) error {
	if g.Phase != PhaseDoubleOffered {
		return ErrWrongPhase
	}
	if p != g.Turn.Opponent() {
		return ErrNotYourTurn
	}
	g.Cube.Value *= 2
	g.Cube.Owner = p
	g.Phase = PhaseRolling
	return nil
}

// DeclineDouble drops the offered double and loses at the current cube value.
func (g *Game) DeclineDouble(p Player) error {
	if g.Phase != PhaseDoubleOffered {
		return ErrWrongPhase
	}
	if p != g.Turn.Opponent() {
		return ErrNotYourTurn
	}
	g.finish(g.Turn, WinDrop)
	return nil
}

// Resign ends the game in the opponent's favor as a single game.
func (g *Game) Resign(p Player) error {
	if g.Phase == PhaseOver {
		return ErrWrongPhase
	}
	g.finish(p.Opponent(), WinResign)
	return nil
}

func (g *Game) winKind(winner Player) WinKind {
	loser := winner.Opponent()
	if g.Board.BorneOff(loser) > 0 {
		return WinSingle
	}
	// Loser still has a checker on the bar or in the winner's home board,
	// which is the loser's points 19 to 24.
	for i := 19; i <= Bar; i++ {
		if g.Board.Checkers[loser][i] > 0 {
			return WinBackgammon
		}
	}
	return WinGammon
}

func (g *Game) finish(winner Player, kind WinKind) {
	mult := 1
	switch kind {
	case WinGammon:
		mult = 2
	case WinBackgammon:
		mult = 3
	}
	g.Phase = PhaseOver
	g.Dice = [2]int{}
	g.plays = nil
	g.Result = &Result{Winner: winner, Kind: kind, Points: mult * g.Cube.Value}
}
