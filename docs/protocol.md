# Backgammon API protocol

Every front end (web, iOS, Android, bots) talks to the server the same way:
a few HTTP calls to create or join a game, then one WebSocket per player for
live play. The server owns all game state and sends a full snapshot after
every change, so clients never need their own copy of the rules.

The Go types for every message live in [`server/protocol.go`](../server/protocol.go).

## Board coordinates

Points are numbered from **each player's own point of view**, the way
players write moves:

| Position | Meaning |
|---|---|
| `1`..`24` | Points. You move from 24 toward 1; your home board is 1..6. |
| `25` | The bar (your hit checkers waiting to enter). |
| `0` | Off (checkers you have borne off). |

`board.checkers.white[i]` and `board.checkers.black[i]` (array indexes 0..25)
give how many checkers each player has at position `i` in **their own**
numbering. White's point `n` is Black's point `25 - n`. To draw a board from
White's side, put White's point `n` and Black's point `25 - n` in the same spot.

> In JSON, `checkers` is an array of two 26-element arrays: index 0 is white,
> index 1 is black.

A move is `{"from": 13, "to": 8, "die": 5}`. The server adds `"hit": true`
when a move hits a blot.

## HTTP

All bodies are JSON. Errors return `{"error": "message"}` with a 4xx status.

### `POST /api/games`

Create a game. The creator always gets the white seat.

```json
{ "mode": "pvp", "cube": true }
```

`mode` is `"pvp"` (two people online) or `"bot"` (against the computer, which
sits as black). `cube` turns the doubling cube on and defaults to `true`.

Response `201`:

```json
{ "game_id": "a1b2c3d4e5f6", "player": "white", "token": "…" }
```

Keep `token` secret: it is the player's identity for this game. Share the
`game_id` (for example as an invite link) so the opponent can join.

### `POST /api/games/{id}/join`

Take the free seat in a `pvp` game. Response `200` is the same shape as above
with `"player": "black"`. Returns `409` if the game is full and `404` if it
does not exist.

### `GET /api/games/{id}`

The current snapshot (see `state` below). Send `Authorization: Bearer <token>`
to see it from your seat; without it you get a spectator view.

### `GET /healthz`

Returns `ok`.

## WebSocket: `GET /api/games/{id}/ws?token=<token>`

Connect with your token to play, or without one to spectate. Browsers cannot
set headers on WebSockets, so the token goes in the query string
(`Authorization: Bearer` also works for native apps). On connect, and after
every change, the server sends a `state` message.

### Server → client

```json
{ "type": "state", "state": { …GameState… } }
{ "type": "error", "error": "not your turn" }
```

`error` only goes to the client whose action was rejected.

`GameState`:

| Field | Meaning |
|---|---|
| `game_id`, `mode` | As created. |
| `you` | Your seat: `"white"`, `"black"`, or `"none"` for spectators. |
| `seated` | `{"white": true, "black": false}`: which seats are taken. |
| `connected` | Which seats have an open connection right now. |
| `game.board` | Checker positions (see above). |
| `game.turn` | Whose turn it is. |
| `game.phase` | `"rolling"`, `"moving"`, `"double_offered"` or `"over"`. |
| `game.dice` | The two dice, or `[0, 0]` before rolling. |
| `game.cube` | `{"value": 2, "owner": "black"}`; owner `"none"` when centered. |
| `game.cube_enabled` | Whether doubling is allowed in this game. |
| `game.result` | When over: `{"winner": "white", "kind": "gammon", "points": 4}`. `kind` is `single`, `gammon`, `backgammon`, `dropped_double` or `resigned`. |
| `legal_plays` | Only for the player on turn while moving: every legal full-turn play. Use it to highlight moves; send one of them back. |
| `can_double` | Whether you may offer a double now. |
| `last_play` | `{"player": "black", "moves": [...]}` for animating the last turn. |

### Client → server

| Message | When |
|---|---|
| `{"type": "roll"}` | Your turn, phase `rolling`. |
| `{"type": "double"}` | Your turn, phase `rolling`, and `can_double`. |
| `{"type": "take"}` / `{"type": "drop"}` | Phase `double_offered` and you are not `turn`. |
| `{"type": "play", "moves": [...]}` | Your turn, phase `moving`. Send the whole turn at once. Moves may be in any legal order. |
| `{"type": "resign"}` | Any time before the game is over. |

If a roll leaves no legal move, the server passes the turn automatically.

### Turn flow

1. Opening roll: the server rolls one die each and the higher die moves first
   with both dice, so the first state is already in phase `moving`.
2. `rolling`: the player on turn may `double`, otherwise `roll`.
3. `double_offered`: the opponent sends `take` (cube doubles, they own it and
   play continues with `rolling`) or `drop` (game over).
4. `moving`: the player sends `play`, then the turn passes.
5. `over`: `game.result` is set.

## Limits of this version

- Games live in memory and are removed after 24 hours without activity, or
  when the server restarts.
- Connections to a game with no activity for 10 minutes are closed (status
  1001, going away), and hosting can also end a connection after 60 minutes.
  Clients should reconnect with the same token; the next `state` message
  brings them up to date.
- Players are guests identified only by their game token. Accounts come later.
