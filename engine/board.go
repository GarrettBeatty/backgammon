// Package engine implements the rules of backgammon with no networking or UI.
//
// Points are numbered from each player's own point of view, the way players
// write moves: a player moves from their 24-point toward their 1-point, and
// their home board is points 1 to 6. Two special positions complete the board:
// Bar (25) holds hit checkers waiting to re-enter, and Off (0) holds checkers
// that have been borne off.
package engine

import (
	"fmt"
	"strings"
)

// Player identifies one side of the board.
type Player int

const (
	White Player = 0
	Black Player = 1
	// NoPlayer is used for a centered cube or a game with no winner yet.
	NoPlayer Player = -1
)

// Opponent returns the other player.
func (p Player) Opponent() Player { return 1 - p }

func (p Player) String() string {
	switch p {
	case White:
		return "white"
	case Black:
		return "black"
	default:
		return "none"
	}
}

// MarshalText lets Player appear as "white"/"black"/"none" in JSON.
func (p Player) MarshalText() ([]byte, error) { return []byte(p.String()), nil }

// UnmarshalText parses "white", "black" or "none".
func (p *Player) UnmarshalText(b []byte) error {
	switch string(b) {
	case "white":
		*p = White
	case "black":
		*p = Black
	case "none", "":
		*p = NoPlayer
	default:
		return fmt.Errorf("unknown player %q", b)
	}
	return nil
}

const (
	// Off is the position of checkers that have been borne off.
	Off = 0
	// Bar is the position of checkers that have been hit.
	Bar = 25
	// CheckersPerPlayer is the number of checkers each side has.
	CheckersPerPlayer = 15
)

// Board holds checker counts for both players, each indexed in that player's
// own numbering (0 = off, 1..24 = points, 25 = bar).
type Board struct {
	Checkers [2][26]int `json:"checkers"`
}

// NewBoard returns the standard starting position.
func NewBoard() Board {
	var b Board
	for p := range 2 {
		b.Checkers[p][24] = 2
		b.Checkers[p][13] = 5
		b.Checkers[p][8] = 3
		b.Checkers[p][6] = 5
	}
	return b
}

// OpponentPoint converts a point in one player's numbering to the other
// player's numbering. It only applies to points 1..24.
func OpponentPoint(point int) int { return 25 - point }

// Pips returns the pip count for p: how far their checkers must travel to bear
// everything off.
func (b *Board) Pips(p Player) int {
	total := 0
	for i := 1; i <= Bar; i++ {
		total += i * b.Checkers[p][i]
	}
	return total
}

// AllHome reports whether every checker p has left on the board is in their
// home board, which is required before bearing off.
func (b *Board) AllHome(p Player) bool {
	for i := 7; i <= Bar; i++ {
		if b.Checkers[p][i] > 0 {
			return false
		}
	}
	return true
}

// BorneOff returns how many checkers p has borne off.
func (b *Board) BorneOff(p Player) int { return b.Checkers[p][Off] }

// Move is a single checker movement using one die.
type Move struct {
	From int  `json:"from"`
	To   int  `json:"to"`
	Die  int  `json:"die"`
	Hit  bool `json:"hit,omitempty"`
}

func (m Move) String() string {
	pos := func(i int) string {
		switch i {
		case Bar:
			return "bar"
		case Off:
			return "off"
		}
		return fmt.Sprint(i)
	}
	s := pos(m.From) + "/" + pos(m.To)
	if m.Hit {
		s += "*"
	}
	return s
}

// Play is the full set of moves made in one turn.
type Play []Move

func (pl Play) String() string {
	parts := make([]string, len(pl))
	for i, m := range pl {
		parts[i] = m.String()
	}
	return strings.Join(parts, " ")
}

// destination returns where a checker on from lands with die, or false if
// the move is illegal for p on this board.
func (b *Board) destination(p Player, from, die int) (int, bool) {
	mine := &b.Checkers[p]
	if from < 1 || from > Bar || mine[from] == 0 {
		return 0, false
	}
	if mine[Bar] > 0 && from != Bar {
		return 0, false
	}
	to := from - die
	if to >= 1 {
		if b.Checkers[p.Opponent()][OpponentPoint(to)] >= 2 {
			return 0, false
		}
		return to, true
	}
	// Bearing off.
	if !b.AllHome(p) {
		return 0, false
	}
	if to == 0 {
		return Off, true
	}
	// A die larger than needed may only bear off the highest checker.
	for i := from + 1; i <= 6; i++ {
		if mine[i] > 0 {
			return 0, false
		}
	}
	return Off, true
}

// apply performs a move that destination has already validated and returns
// the move with its destination and hit flag filled in.
func (b *Board) apply(p Player, from, to, die int) Move {
	m := Move{From: from, To: to, Die: die}
	b.Checkers[p][from]--
	b.Checkers[p][to]++
	if to != Off {
		opp := &b.Checkers[p.Opponent()]
		op := OpponentPoint(to)
		if opp[op] == 1 {
			opp[op] = 0
			opp[Bar]++
			m.Hit = true
		}
	}
	return m
}

// LegalPlays returns every legal way for p to play the given dice, one entry
// per distinct resulting position. It applies the rules that a player must use
// as many dice as possible and, if only one of two different dice can be used,
// must use the larger. If no move is possible it returns a single empty play.
func (b *Board) LegalPlays(p Player, d1, d2 int) []Play {
	var orders [][]int
	if d1 == d2 {
		orders = [][]int{{d1, d1, d1, d1}}
	} else {
		orders = [][]int{{d1, d2}, {d2, d1}}
	}

	type result struct {
		play  Play
		board Board
	}
	var results []result
	best := 0
	var walk func(board Board, dice []int, sofar Play)
	walk = func(board Board, dice []int, sofar Play) {
		moved := false
		if len(dice) > 0 {
			die := dice[0]
			for from := Bar; from >= 1; from-- {
				to, ok := board.destination(p, from, die)
				if !ok {
					continue
				}
				moved = true
				next := board
				m := next.apply(p, from, to, die)
				walk(next, dice[1:], append(append(Play{}, sofar...), m))
			}
		}
		if !moved {
			if len(sofar) > best {
				best = len(sofar)
				results = results[:0]
			}
			if len(sofar) == best {
				results = append(results, result{sofar, board})
			}
		}
	}
	for _, order := range orders {
		walk(*b, order, nil)
	}

	// Only one of two different dice playable: the larger must be used if it can be.
	if d1 != d2 && best == 1 {
		hi := max(d1, d2)
		var withHi []result
		for _, r := range results {
			if r.play[0].Die == hi {
				withHi = append(withHi, r)
			}
		}
		if len(withHi) > 0 {
			results = withHi
		}
	}

	seen := make(map[Board]bool)
	plays := []Play{}
	for _, r := range results {
		if seen[r.board] {
			continue
		}
		seen[r.board] = true
		if r.play == nil {
			r.play = Play{}
		}
		plays = append(plays, r.play)
	}
	return plays
}

// ApplyPlay returns the board after p makes play. It does not check that the
// play is legal; use Game.Play for validated moves.
func (b Board) ApplyPlay(p Player, play Play) Board {
	for _, m := range play {
		b.apply(p, m.From, m.To, m.Die)
	}
	return b
}
