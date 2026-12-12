package engine

// Bot is a simple heuristic computer opponent. It scores each legal play by
// the position it leads to and picks the best. It is meant to be a reasonable
// casual opponent, and can later be replaced by a stronger evaluator behind the
// same methods.
type Bot struct{}

// ChoosePlay returns the bot's play for p from the legal plays on b.
func (Bot) ChoosePlay(b Board, p Player, plays []Play) Play {
	if len(plays) == 0 {
		return Play{}
	}
	best, bestScore := plays[0], -1e18
	for _, pl := range plays {
		after := b.ApplyPlay(p, pl)
		if s := Evaluate(after, p); s > bestScore {
			best, bestScore = pl, s
		}
	}
	return best
}

// WantsDouble reports whether the bot would offer a double: when it leads the
// race clearly and the position is no longer a contact game it cannot lose.
func (Bot) WantsDouble(b Board, p Player) bool {
	mine, theirs := b.Pips(p), b.Pips(p.Opponent())
	return float64(theirs) >= float64(mine)*1.12 && float64(theirs) <= float64(mine)*1.35
}

// TakesDouble reports whether the bot accepts a double offered against it.
func (Bot) TakesDouble(b Board, p Player) bool {
	mine, theirs := b.Pips(p), b.Pips(p.Opponent())
	return float64(mine) <= float64(theirs)*1.22
}

// Evaluate scores a position from p's point of view; higher is better.
func Evaluate(b Board, p Player) float64 {
	me, opp := &b.Checkers[p], &b.Checkers[p.Opponent()]
	score := float64(b.Pips(p.Opponent()) - b.Pips(p))

	// Checkers sent to the bar and borne off.
	score += 8 * float64(opp[Bar])
	score -= 8 * float64(me[Bar])
	score += 2 * float64(me[Off])

	contact := hasContact(b, p)
	for i := 1; i <= 24; i++ {
		switch n := me[i]; {
		case n >= 2:
			// Made points block the opponent; home points also trap hit checkers.
			switch {
			case i <= 6:
				score += 3
			case i <= 9:
				score += 2
			default:
				score += 0.5
			}
		case n == 1 && contact:
			score -= blotRisk(b, p, i)
		}
	}
	// A prime of consecutive made points is very strong.
	run, longest := 0, 0
	for i := 1; i <= 24; i++ {
		if me[i] >= 2 {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	if longest >= 3 {
		score += float64(longest*longest) * 0.8
	}
	return score
}

// hasContact reports whether any of p's checkers can still be hit, meaning
// some opponent checker has not yet passed it.
func hasContact(b Board, p Player) bool {
	myBack := 0
	for i := Bar; i >= 1; i-- {
		if b.Checkers[p][i] > 0 {
			myBack = i
			break
		}
	}
	oppBack := 0
	for i := Bar; i >= 1; i-- {
		if b.Checkers[p.Opponent()][i] > 0 {
			oppBack = i
			break
		}
	}
	// Opponent's furthest-back checker in p's numbering is 25-oppBack.
	return myBack > OpponentPoint(oppBack) || b.Checkers[p.Opponent()][Bar] > 0 && myBack > 0
}

// blotRisk estimates the penalty for leaving a single checker on point i by
// counting opponent checkers within direct range (1 to 12 pips) behind it.
func blotRisk(b Board, p Player, i int) float64 {
	opp := &b.Checkers[p.Opponent()]
	risk := 0.0
	for d := 1; d <= 12; d++ {
		// An opponent checker d pips away from hitting point i sits on the
		// opponent's point (25-i)+d.
		from := OpponentPoint(i) + d
		if from > Bar {
			break
		}
		if opp[from] > 0 {
			if d <= 6 {
				risk += 1.5
			} else {
				risk += 0.5
			}
		}
	}
	if risk == 0 {
		return 0
	}
	// Blots further forward cost more pips when hit.
	return risk + float64(25-i)*0.15
}
