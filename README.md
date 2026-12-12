# Backgammon

An online backgammon game with a Go backend, built so that any front end
(website, iOS, Android) can be plugged in through the same API.

## Plan

1. **Game engine** (`engine/`): the rules of backgammon as a standalone Go
   package with no networking: board, legal moves, bearing off, the doubling
   cube, scoring, and a simple computer opponent.
2. **Server**: HTTP for creating and joining games, WebSockets for live play,
   with a documented message protocol that every front end speaks. Supports
   online player vs. player (guests with invite links) and player vs. computer.
3. **Web front end**: React + TypeScript, talking only to the public API.
4. **Deploy for free on Google Cloud**: the Go server on Cloud Run's free
   tier, deployed from GitHub Actions. See [docs/deploy.md](docs/deploy.md).

## Development

```sh
go test ./...                                # run all tests
ALLOWED_ORIGINS='*' go run ./cmd/server      # API on http://localhost:8080
```

Front ends talk to the server using the API in [docs/protocol.md](docs/protocol.md).

| Path | What it is |
|---|---|
| `engine/` | Rules, game state, scoring, computer opponent |
| `server/` | HTTP + WebSocket API and in-memory game rooms |
| `cmd/server/` | The server binary |
