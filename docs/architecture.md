# Architecture

This is the map of GoTeamWork 2.0: what each package does, how a message moves
through the system, and why it is built this way. Older notes in this folder
(`design.md`, `report.md`, `finalreport.md`) describe the first version.

## The one rule: Go owns everything

The first version had two clients: the React app spoke HTTP and SSE to the
host by itself, kept its own state machine, and the Go side had a parallel
copy of the same logic. Bugs came from the two copies drifting apart.

Now the frontend is a view:

- It calls Go methods through the generated bindings in `frontend/wailsjs/go/app`.
- It listens to a handful of Wails events (`gtw:event`, `gtw:connection`,
  `gtw:transfer`, `gtw:host`, `gtw:clipboard`, `gtw:notice`).
- It holds no tokens, no URLs and no network code.

If something matters for correctness, it lives in Go and has a Go test.

## Packages

```
main.go                 Wails window, native file drop, binds *app.App
internal/
  app/                  everything the window can ask for
  model/                shared types: users, rooms, entries, events
  server/               room and history rules, no HTTP (the "service")
  history/              per-room entry list with a SHA-256 hash chain
  httpapi/              HTTP + WebSocket front of the service
  realtime/             WebSocket hub with bounded per-client queues
  auth/                 session tokens (HS256, pinned algorithm, expiry)
  client/               typed client for httpapi, used by guests and the host
  secure/               TLS identity, fingerprint pinning, join codes
  transfer/             scan → tar → zstd stream, and back
  archive/              safe tar writer/reader (no symlinks, no zip-slip)
  discovery/            mDNS advertise/browse, subnet probe fallback
  clipboard/            OS clipboard read/write/watch
  cursor/               pointer position per OS (replaces robotgo)
```

### model: one interface for everything you can share

Everything posted to a room is an `Entry` with a `Body`. `Body` is a small
sealed interface:

```go
type Body interface {
    Kind() Kind          // "chat", "text", "image", "files"
    Preview() string     // one line for lists and notifications
    Normalize() error    // validate and clean what a client sent
    clone() Body         // unexported: only this package can add kinds
}
```

`Chat`, `Text`, `Image` and `Files` implement it. JSON carries `kind` plus
`body`, and `Entry.UnmarshalJSON` uses a registry to build the right type.
Adding a new kind means one new type and one registry line; nothing else in
the server changes. The unexported `clone` method keeps other packages from
inventing kinds the server doesn't know how to store.

Further reading: Effective Go on interfaces
(https://go.dev/doc/effective_go#interfaces), and the "sealed interface"
pattern used by `go/ast` (the unexported `exprNode()` method).

### server: rules without transport

`server.Service` holds users, rooms, invites and history behind one mutex. It
never touches HTTP. Each method returns copies of what it changed and queues
events in an outbox that is flushed *after* the lock is released, so a slow
WebSocket can never block a room operation. This is why the service has 90%+
test coverage with plain function calls.

### httpapi + realtime: thin fronts

`httpapi` turns requests into service calls and service errors into status
codes. The user is always taken from the session token, never from the
request body. `realtime.Hub` gives each WebSocket a bounded queue (256
events); a client that can't keep up is dropped and reconnects, instead of
growing memory on the host.

Why WebSocket instead of SSE: one connection that both sides can write to,
built-in ping/pong for dead-peer detection, and no browser limit of six SSE
connections per origin. Library: https://github.com/coder/websocket.

### app: the desktop side

`app.App` is the only type bound to the frontend. It has two roles that can
run together on the host computer:

- **Host** (`host.go`): starts the TLS listener, the service, mDNS
  advertising and the join-code gate. The host also joins its own server as a
  normal guest through the same client code, so there is one code path.
- **Session** (`session.go`): connects to a host, pins its certificate,
  keeps the event stream alive with backoff, and forwards events to the UI.

Rooms, files and clipboard each have their own file. `files.go` tracks
transfers so the UI can show progress and cancel.

## Sharing a folder, step by step

1. The user drops a folder. Wails gives Go the real path
   (`runtime.OnFileDrop`).
2. `transfer.Scan` lists the files and totals the size. `ChooseEncoding`
   picks `zstd` unless 90%+ of the bytes are already compressed formats.
3. The guest posts a `Files` entry (names and sizes only, never local paths).
   Everyone in the room sees it as "pending".
4. A goroutine streams tar → zstd → `io.Pipe` → HTTPS `PUT`. Nothing is
   written to a temp archive on the sender.
5. The host writes the stream to disk as-is and marks the entry "ready".
6. A receiver downloads the stream and unpacks it into a staging folder,
   then renames it into `~/Downloads/GoTeamWork`, adding " (2)" if the name
   is taken.

The host never decompresses anything, so its CPU stays idle during big
transfers. Benchmarks in `internal/transfer` (zstd fastest level): about
850 MB/s on text-like data, and pass-through for already compressed files.

Further reading: the zstd format (RFC 8878), and
https://github.com/klauspost/compress/tree/master/zstd for the Go encoder.

## Discovery

The host advertises `_goteamwork._tcp` over mDNS with TXT records for the
protocol version, its name and a short fingerprint. Guests browse for two
seconds; if nothing answers (many office and school networks block
multicast), they probe the local subnet (capped at a /22, about 1000 addresses) for the port and check
`/api/info`. Either way, the TLS pin decides whether the host is trusted;
discovery only finds candidates.

Further reading: RFC 6762 (mDNS) and RFC 6763 (DNS-SD).

## Size

| | Before | After |
| --- | --- | --- |
| Stripped Linux binary | 17.3 MB | 14.5 MB |
| gzip of the binary | 8.7 MB | 5.9 MB |
| Frontend assets | 3.3 MB | 0.3 MB |
| Indirect Go modules | 62 | 32 |

Most of the saving came from WebP gopher art and from dropping robotgo and
archiver. TLS, zstd, mDNS and WebSocket were added and still came out smaller.
