package realtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/Rc121122/GoTeamWork/internal/model"
)

type presence struct {
	mu     sync.Mutex
	events []string
	ch     chan string
}

func newPresence() *presence { return &presence{ch: make(chan string, 16)} }

func (p *presence) add(s string) {
	p.mu.Lock()
	p.events = append(p.events, s)
	p.mu.Unlock()
	p.ch <- s
}

func (p *presence) wait(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-p.ch:
		if got != want {
			t.Fatalf("presence = %q, want %q", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %q", want)
	}
}

// setup serves the hub; the user ID comes from the ?u= query for tests.
func setup(t *testing.T) (*Hub, *presence, string) {
	t.Helper()
	h := NewHub()
	p := newPresence()
	h.OnConnect = func(id string) { p.add("on:" + id) }
	h.OnDisconnect = func(id string) { p.add("off:" + id) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("u")
		h.Serve(w, r, id, model.Event{Type: model.EventConnected, Data: model.ConnectedPayload{UserID: id}})
	}))
	t.Cleanup(func() { h.Close(); srv.Close() })
	return h, p, "ws" + strings.TrimPrefix(srv.URL, "http")
}

func dial(t *testing.T, url, user string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, url+"?u="+user, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func read(t *testing.T, c *websocket.Conn) model.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, b, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ev model.Event
	if err := json.Unmarshal(b, &ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

func TestHelloPublishAndBroadcast(t *testing.T) {
	h, p, url := setup(t)
	a := dial(t, url, "a")
	p.wait(t, "on:a")
	b := dial(t, url, "b")
	p.wait(t, "on:b")

	if ev := read(t, a); ev.Type != model.EventConnected {
		t.Fatalf("first event = %s", ev.Type)
	}
	read(t, b)
	if !h.Online("a") || h.Online("nobody") {
		t.Fatal("Online wrong")
	}

	h.Publish([]string{"b", "ghost"}, model.Event{Type: model.EventEntryAdded, Data: "only-b"})
	h.Broadcast(model.Event{Type: model.EventUserCreated, Data: "all"})

	if ev := read(t, b); ev.Type != model.EventEntryAdded || ev.Data != "only-b" {
		t.Fatalf("b got %+v", ev)
	}
	if ev := read(t, b); ev.Type != model.EventUserCreated {
		t.Fatalf("b got %+v", ev)
	}
	if ev := read(t, a); ev.Type != model.EventUserCreated {
		t.Fatalf("a should only get the broadcast, got %+v", ev)
	}
}

func TestDisconnectReportsOffline(t *testing.T) {
	h, p, url := setup(t)
	c := dial(t, url, "a")
	p.wait(t, "on:a")
	c.Close(websocket.StatusNormalClosure, "bye")
	p.wait(t, "off:a")
	if h.Online("a") {
		t.Fatal("still online after close")
	}
}

func TestNewConnectionReplacesOld(t *testing.T) {
	h, p, url := setup(t)
	old := dial(t, url, "a")
	p.wait(t, "on:a")
	read(t, old)
	fresh := dial(t, url, "a")
	read(t, fresh)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _, err := old.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("old connection closed with %v", err)
	}
	h.Publish([]string{"a"}, model.Event{Type: model.EventEntryAdded})
	if ev := read(t, fresh); ev.Type != model.EventEntryAdded {
		t.Fatalf("fresh got %+v", ev)
	}
	select {
	case ev := <-p.ch:
		t.Fatalf("replacement must not flap presence, got %q", ev)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestSlowClientIsDropped(t *testing.T) {
	h, p, url := setup(t)
	h.mu.Lock()
	h.QueueSize = 2 // affects new connections only
	h.mu.Unlock()
	c := dial(t, url, "slow")
	p.wait(t, "on:slow")
	// Never read: the queue fills and the hub must drop us, not block.
	done := make(chan struct{})
	go func() {
		for i := 0; i < 10_000; i++ {
			h.Publish([]string{"slow"}, model.Event{Type: model.EventEntryAdded, Data: strings.Repeat("x", 1024)})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Publish blocked on a slow client")
	}
	p.wait(t, "off:slow")
	_ = c
}

func TestCloseRefusesNewConnections(t *testing.T) {
	h, p, url := setup(t)
	c := dial(t, url, "a")
	p.wait(t, "on:a")
	read(t, c)
	h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("close status = %v", err)
	}
	c2, _, err := websocket.Dial(ctx, url+"?u=b", nil)
	if err == nil {
		_, _, err = c2.Read(ctx)
		if websocket.CloseStatus(err) != websocket.StatusGoingAway {
			t.Fatalf("new connection after Close: %v", err)
		}
	}
}

func TestRejectsCrossOriginBrowser(t *testing.T) {
	_, _, url := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, url+"?u=a", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin dial: err=%v resp=%v", err, resp)
	}
}
