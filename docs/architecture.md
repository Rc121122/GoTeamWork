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
  remote/               internet sharing through tailcat (off in -tags nointernet)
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

### The clipboard gopher

Wails v2 has one window, so the gopher borrows it. `internal/overlay` saves
the window's frame, stacking and the app that had focus, shrinks the window
next to the pointer and floats it above everything (also over full-screen
apps on macOS), showing it without taking focus for a copy so the next paste
still goes where you were. The picker does take focus, and `Exit` hands it
back. macOS and Windows do this natively; Linux uses portable Wails calls.
`internal/hotkey` registers Control+Shift+V with each system's hotkey
service, and `internal/clipboard` polls the clipboard's change counter and
checks the private markers described in [security.md](security.md).

## Sharing a folder, step by step

1. The user drops a folder. Wails gives Go the real path
   (`runtime.OnFileDrop`).
2. `transfer.Scan` lists the files and totals the size. The guest posts a
   `Files` entry (names and sizes only, never local paths), and everyone in
   the room sees it at once.
3. A goroutine streams tar → frames → `io.Pipe` → HTTPS `PUT`. Nothing is
   written to a temp archive on the sender.
4. The host writes the stream to disk as it arrives. A receiver can press
   **Download now** straight away: the host streams the same file to them
   while it is still growing (`internal/httpapi/live.go`). When the upload
   ends the entry turns "ready" and later downloads read the stored copy.
5. The receiver decodes frames on every core, unpacks into a staging folder
   (small files are written by a pool of goroutines), then renames the result
   into `~/Downloads/GoTeamWork`, adding " (2)" if the name is taken.

The host never decompresses anything, so its CPU stays idle during big
transfers.

### The frames encoding

The first version sent one zstd stream. Measuring it showed three problems,
and `internal/transfer/frames.go` answers each:

| Problem | Fix |
| --- | --- |
| One zstd stream uses one core to compress and one to decompress | 1 MiB chunks, each its own zstd frame, compressed and decompressed in parallel |
| A folder with code and a video got compressed end to end, video included | each chunk is compressed or sent raw; file names flag media and archives, and a 32 KB trial compression catches the rest |
| On slow Wi-Fi the CPU sat idle while the network was full | the sender raises the zstd level while finished chunks are queuing for the network, and drops back when the CPU falls behind (like `zstd --adapt`) |

Measuring also found that packing a folder of 12,000 small files spent most
of its time in the garbage collector, because every file got a fresh 1 MiB
read buffer. One shared buffer cut packing it as plain tar from 7.5 s of CPU
to 0.15 s.

### Measurements

Linux, 4 cores, files in the page cache. "Before" is the first version of
this rewrite; times are from start of packing to the last file written on the
receiver, over one link of the given speed.

| Data | Before @110 MB/s | After @110 MB/s | Before @25 MB/s | After @25 MB/s |
| --- | --- | --- | --- | --- |
| Go source tree, 12k files, 163 MB | 1.88 s | 0.33 s | 1.82 s | 1.37 s |
| Project folder + 300 MB video | 3.97 s | 3.18 s | 14.2 s | 13.9 s |
| 400 MB log file | 1.37 s | 1.02 s | 4.39 s | 4.43 s |
| 300 MB of libraries | 1.01 s | 0.87 s | 3.92 s | 3.75 s |
| 600 MB of video | 5.72 s | 5.72 s | 25.2 s | 25.2 s |

Through the host, sharer and receiver each on 25 MB/s, waiting for the upload
before downloading (before) versus downloading live (after):

| Data | Before | After |
| --- | --- | --- |
| Go source tree | 2.73 s | 1.37 s |
| 400 MB log file | 8.85 s | 4.42 s |
| Project folder + video | 27.9 s | 13.96 s |

To run them yourself:

```bash
go test -tags xferbench -run TestXferBench -v -timeout 1h ./internal/transfer -args -data DIR -bw 25,110
go test -tags xferbench -run TestRelayBench -v -timeout 1h ./internal/httpapi -args -data DIR -bw 25
```

Each subfolder of `DIR` is one dataset. The video rows show the limit: data
that is already compressed only moves as fast as the network.

Further reading: the zstd format (RFC 8878); the klauspost/compress encoder,
https://github.com/klauspost/compress/tree/master/zstd; pzstd and zstdmt,
which split input into independent frames for the same reason; and the Go
GC guide, https://go.dev/doc/gc-guide, for why short-lived 1 MiB buffers hurt.

## Discovery

The host advertises `_goteamwork._tcp` over mDNS with TXT records for the
protocol version, its name and a short fingerprint. Guests browse for two
seconds; if nothing answers (many office and school networks block
multicast), they probe the local subnet (capped at a /22, about 1000 addresses) for the port and check
`/api/info`. Either way, the TLS pin decides whether the host is trusted;
discovery only finds candidates.

Further reading: RFC 6762 (mDNS) and RFC 6763 (DNS-SD).

## Size

| | First version | LAN only (`nointernet`) | With internet sharing |
| --- | --- | --- | --- |
| Stripped Linux binary | 17.3 MB | 14.9 MB | 28.6 MB |
| gzip of the binary | 8.7 MB | 5.9 MB | 10.6 MB |
| Frontend assets | 3.3 MB | 0.24 MB | 0.24 MB |

The LAN-only build is smaller than the first version even with TLS, zstd,
mDNS and WebSocket added: dropping robotgo and archiver paid for them, and
the gopher is now SVG (the global shortcut, the overlay and the private-item
checks added no dependencies and the build still shrank by about 70 KB). Internet sharing roughly doubles the binary, because tailcat
brings Tailscale's networking stack (WireGuard, gVisor's userspace TCP/IP,
NAT traversal). `build/tailcat-tags.txt` already removes about 4 MB of
Tailscale features tailcat does not use.
