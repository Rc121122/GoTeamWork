// Package realtime pushes events from the host to connected clients over
// WebSockets. It replaces the old Server-Sent Events code.
//
// Each connection gets its own bounded send queue and writer goroutine.
// Publishing never blocks: if a client cannot keep up and its queue fills, the
// hub drops that connection instead of stalling everyone else (the old SSE
// code wrote to each client in turn while holding a lock, so one slow client
// delayed every broadcast). A dropped client reconnects and resyncs its
// timeline by hash.
//
// Pings detect dead peers both ways, so presence (online/offline) is accurate
// even when a laptop sleeps without closing its socket.
package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/Rc121122/GoTeamWork/internal/model"
)

// Defaults for Hub settings.
const (
	DefaultQueueSize    = 256
	DefaultPingInterval = 20 * time.Second
	DefaultWriteTimeout = 10 * time.Second
)

// Hub tracks one live connection per user and fans events out to them.
// Create it with NewHub; set the callbacks before serving.
type Hub struct {
	// OnConnect and OnDisconnect report presence changes. They are called
	// without the hub's lock held, so they may publish events.
	OnConnect    func(userID string)
	OnDisconnect func(userID string)

	QueueSize    int
	PingInterval time.Duration
	WriteTimeout time.Duration
	Log          *slog.Logger

	mu     sync.Mutex
	conns  map[string]*conn
	closed bool
}

type conn struct {
	userID string
	ws     *websocket.Conn
	send   chan []byte
	done   chan struct{} // closed by stop
	once   sync.Once
	reason string
	code   websocket.StatusCode
}

// stop asks the connection to close with code and reason. It reports whether
// this call was the one that stopped it. Safe from any goroutine.
func (c *conn) stop(code websocket.StatusCode, reason string) (first bool) {
	c.once.Do(func() {
		c.code, c.reason = code, reason
		close(c.done)
		first = true
	})
	return first
}

// NewHub returns a Hub with default settings.
func NewHub() *Hub {
	return &Hub{
		QueueSize:    DefaultQueueSize,
		PingInterval: DefaultPingInterval,
		WriteTimeout: DefaultWriteTimeout,
		Log:          slog.Default(),
		conns:        map[string]*conn{},
	}
}

// Publish sends ev to the listed users that are connected.
func (h *Hub) Publish(userIDs []string, ev model.Event) {
	msg, err := json.Marshal(ev)
	if err != nil {
		h.Log.Error("realtime: marshal event", "type", ev.Type, "err", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range userIDs {
		if c, ok := h.conns[id]; ok {
			h.enqueueLocked(c, msg)
		}
	}
}

// Broadcast sends ev to every connected user.
func (h *Hub) Broadcast(ev model.Event) {
	msg, err := json.Marshal(ev)
	if err != nil {
		h.Log.Error("realtime: marshal event", "type", ev.Type, "err", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.conns {
		h.enqueueLocked(c, msg)
	}
}

func (h *Hub) enqueueLocked(c *conn, msg []byte) {
	select {
	case c.send <- msg:
	default:
		if c.stop(websocket.StatusPolicyViolation, "too slow, reconnect to resync") {
			h.Log.Warn("realtime: client too slow, dropping connection", "user", c.userID)
			// The writer may be blocked on this client's full TCP buffer, and
			// a polite close handshake would wait on the same client, so cut
			// the connection now. The client sees it and reconnects.
			go c.ws.CloseNow()
		}
	}
}

// Online reports whether userID has a live connection.
func (h *Hub) Online(userID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.conns[userID]
	return ok
}

const replacedReason = "replaced by a newer connection"

// ErrClosed is returned by Serve after Close.
var ErrClosed = errors.New("realtime: hub closed")

// Serve upgrades the request to a WebSocket for an already authenticated
// user, sends hello first, and then streams events until the client goes
// away. A newer connection for the same user replaces the older one.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, userID string, hello model.Event) error {
	ws, err := websocket.Accept(w, r, nil) // rejects cross-origin browser pages
	if err != nil {
		return err
	}
	ws.SetReadLimit(4096) // clients only send control frames

	c := &conn{userID: userID, ws: ws, send: make(chan []byte, h.QueueSize), done: make(chan struct{})}
	hb, _ := json.Marshal(hello)
	c.send <- hb

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		ws.Close(websocket.StatusGoingAway, "server shutting down")
		return ErrClosed
	}
	old, replaced := h.conns[userID]
	h.conns[userID] = c
	h.mu.Unlock()

	if replaced {
		old.stop(websocket.StatusPolicyViolation, replacedReason)
	} else if h.OnConnect != nil {
		h.OnConnect(userID)
	}

	h.run(r.Context(), c)

	h.mu.Lock()
	last := h.conns[userID] == c
	if last {
		delete(h.conns, userID)
	}
	h.mu.Unlock()
	if last && h.OnDisconnect != nil {
		h.OnDisconnect(userID)
	}
	return nil
}

func (h *Hub) run(reqCtx context.Context, c *conn) {
	// CloseRead handles pings, pongs and close frames from the client and
	// cancels readCtx when the client goes away. It gets a background
	// context on purpose: cancelling it would drop the TCP connection
	// without a close frame, and we want to tell the client why we stop.
	readCtx := c.ws.CloseRead(context.Background())
	ticker := time.NewTicker(h.PingInterval)
	defer ticker.Stop()

	for {
		select {
		case msg := <-c.send:
			wctx, cancel := context.WithTimeout(readCtx, h.WriteTimeout)
			err := c.ws.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				c.stop(websocket.StatusInternalError, "write failed")
			}
		case <-ticker.C:
			pctx, cancel := context.WithTimeout(readCtx, h.WriteTimeout)
			err := c.ws.Ping(pctx)
			cancel()
			if err != nil {
				c.stop(websocket.StatusGoingAway, "ping timeout")
			}
		case <-reqCtx.Done():
			c.stop(websocket.StatusGoingAway, "server shutting down")
		case <-readCtx.Done():
			c.ws.CloseNow()
			return
		case <-c.done:
			code, reason := c.code, c.reason
			if code == websocket.StatusPolicyViolation && reason != replacedReason {
				c.ws.CloseNow() // already cut in enqueueLocked
				return
			}
			c.ws.Close(code, reason)
			return
		}
	}
}

// Close disconnects everyone and refuses new connections.
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	conns := h.conns
	h.conns = map[string]*conn{}
	h.mu.Unlock()
	for _, c := range conns {
		c.stop(websocket.StatusGoingAway, "server shutting down")
	}
}
