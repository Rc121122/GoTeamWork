package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/client"
	"github.com/Rc121122/GoTeamWork/internal/model"
)

// fakeRuntime records events instead of talking to Wails.
type fakeRuntime struct {
	mu      sync.Mutex
	events  []recorded
	opened  []string
	minSize [2]int
	placed  []bool
}

type recorded struct {
	name string
	data any
}

func (f *fakeRuntime) Emit(name string, data any) {
	f.mu.Lock()
	f.events = append(f.events, recorded{name, data})
	f.mu.Unlock()
}
func (f *fakeRuntime) OpenPath(p string)                  { f.mu.Lock(); f.opened = append(f.opened, p); f.mu.Unlock() }
func (f *fakeRuntime) PickFiles(string) ([]string, error) { return nil, nil }
func (f *fakeRuntime) SetMinSize(w, h int) {
	f.mu.Lock()
	f.minSize = [2]int{w, h}
	f.mu.Unlock()
}
func (f *fakeRuntime) PlaceWindow(on bool, w, h, x, y int, hasXY bool) {
	f.mu.Lock()
	f.placed = append(f.placed, on)
	f.mu.Unlock()
}
func (f *fakeRuntime) ShowWindow() {}

// waitFor polls until an event matching ok was emitted.
func (f *fakeRuntime) waitFor(t *testing.T, what string, ok func(recorded) bool) recorded {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for _, e := range f.events {
			if ok(e) {
				f.mu.Unlock()
				return e
			}
		}
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
	return recorded{}
}

func hostEvent(typ model.EventType) func(recorded) bool {
	return func(r recorded) bool {
		ev, ok := r.data.(client.RawEvent)
		return r.name == EventHost && ok && ev.Type == typ
	}
}

func newTestApp(t *testing.T) (*App, *fakeRuntime) {
	t.Helper()
	dir := t.TempDir()
	a := New(Options{
		ConfigDir:    filepath.Join(dir, "config"),
		DataDir:      filepath.Join(dir, "data"),
		DownloadsDir: filepath.Join(dir, "downloads"),
	})
	a.opts.Port = -1 // invalid port: listen fails and falls back to a random one
	rt := &fakeRuntime{}
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx, a.stop, a.rt = ctx, cancel, rt // no clipboard watcher in tests
	a.clip = newClipWatch()
	t.Cleanup(func() { Stop(a) })
	return a, rt
}

func TestHostJoinChatAndShareFiles(t *testing.T) {
	hostApp, hostRT := newTestApp(t)
	info, err := hostApp.StartHost("Rick's Mac")
	if err != nil {
		t.Fatal(err)
	}
	if info.JoinCode == "" || info.Port == 0 {
		t.Fatalf("host info = %+v", info)
	}
	addr := "127.0.0.1:" + strconv.Itoa(info.Port)

	// The host joins its own server to take part.
	me, err := hostApp.JoinOwnHost("Rick")
	if err != nil || !me.IsHost {
		t.Fatalf("JoinOwnHost = %+v, %v", me, err)
	}
	room, err := hostApp.CreateRoom("Team")
	if err != nil {
		t.Fatal(err)
	}

	guest, guestRT := newTestApp(t)

	// Without the code a new host is refused before any network traffic.
	if _, err := guest.Connect(ConnectRequest{Address: addr, Name: "Ann"}); err == nil {
		t.Fatal("connected without a join code")
	}
	// A code for a different host fails the key check.
	other, _ := newTestApp(t)
	otherInfo, _ := other.StartHost("other")
	_, err = guest.Connect(ConnectRequest{Address: addr, JoinCode: otherInfo.JoinCode, Name: "Ann"})
	if err == nil || !strings.Contains(err.Error(), "security check failed") {
		t.Fatalf("wrong host's code: err = %v", err)
	}

	sess, err := guest.Connect(ConnectRequest{Address: addr, JoinCode: info.JoinCode, Name: "Ann"})
	if err != nil {
		t.Fatal(err)
	}
	if sess.ServerName != "Rick's Mac" || sess.Fingerprint != info.Fingerprint {
		t.Fatalf("session = %+v, host fp %s", sess, info.Fingerprint)
	}
	guestRT.waitFor(t, "online", func(r recorded) bool {
		cs, ok := r.data.(ConnectionState)
		return r.name == EventConnection && ok && cs.State == "online"
	})

	if err := guest.RequestJoin(room.ID); err != nil {
		t.Fatal(err)
	}
	hostRT.waitFor(t, "join request", hostEvent(model.EventJoinRequest))
	if _, err := hostApp.ApproveJoin(room.ID, sess.User.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := hostApp.SendChat(room.ID, "welcome"); err != nil {
		t.Fatal(err)
	}
	guestRT.waitFor(t, "chat", hostEvent(model.EventEntryAdded))

	src := t.TempDir()
	payload := bytes.Repeat([]byte("GoTeamWork "), 100_000)
	os.WriteFile(filepath.Join(src, "notes.txt"), payload, 0o644)
	shared, err := hostApp.ShareFiles([]string{filepath.Join(src, "notes.txt")})
	if err != nil {
		t.Fatal(err)
	}
	guestRT.waitFor(t, "files ready", func(r recorded) bool {
		ev, ok := r.data.(client.RawEvent)
		if r.name != EventHost || !ok || ev.Type != model.EventEntryUpdated {
			return false
		}
		var e model.Entry
		json.Unmarshal(ev.Data, &e)
		f, ok := e.Body.(*model.Files)
		return ok && e.ID == shared.ID && f.Status == model.FileReady
	})

	paths, err := guest.Download(shared.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(paths[0])
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("downloaded %d bytes, err %v", len(got), err)
	}
	// A second download does not overwrite the first.
	again, err := guest.Download(shared.ID)
	if err != nil || again[0] == paths[0] {
		t.Fatalf("second download = %v, %v", again, err)
	}
	if err := guest.RevealPath(paths[0]); err != nil {
		t.Fatal(err)
	}
	if err := guest.RevealPath("/etc/passwd"); err == nil {
		t.Fatal("RevealPath allowed a path outside downloads")
	}

	// Reconnect later without typing the code: the key was remembered.
	guest.Disconnect()
	if _, err := guest.Connect(ConnectRequest{Address: addr, Name: "Ann again"}); err != nil {
		t.Fatalf("rejoin with remembered key: %v", err)
	}

	ov, err := hostApp.HostOverview()
	if err != nil || len(ov.Users) != 3 || len(ov.Rooms) != 1 {
		t.Fatalf("overview = %+v, %v", ov, err)
	}
}

func TestRejoinAfterHostRestart(t *testing.T) {
	hostApp, _ := newTestApp(t)
	info, err := hostApp.StartHost("host")
	if err != nil {
		t.Fatal(err)
	}
	guest, _ := newTestApp(t)
	addr := "127.0.0.1:" + strconv.Itoa(info.Port)
	if _, err := guest.Connect(ConnectRequest{Address: addr, JoinCode: info.JoinCode, Name: "Ann"}); err != nil {
		t.Fatal(err)
	}
	guest.Disconnect()

	// The host restarts (new port, new session tokens) but keeps its key
	// and its join code, so the guest gets back in without typing anything.
	hostApp.StopHost()
	again, err := hostApp.StartHost("host")
	if err != nil {
		t.Fatal(err)
	}
	if again.JoinCode != info.JoinCode || again.Fingerprint != info.Fingerprint {
		t.Fatalf("restart changed the code or key: %+v vs %+v", again, info)
	}
	addr = "127.0.0.1:" + strconv.Itoa(again.Port)
	// The port changed, so the guest finds the host by its remembered key.
	if _, err := guest.Connect(ConnectRequest{Address: addr, Name: "Ann"}); err != nil {
		t.Fatalf("rejoin after restart: %v", err)
	}
	guest.Disconnect()

	// After "New code" the remembered code no longer works.
	if _, err := hostApp.NewJoinCode(); err != nil {
		t.Fatal(err)
	}
	if _, err := guest.Connect(ConnectRequest{Address: addr, Name: "Ann"}); err == nil {
		t.Fatal("old code still worked after the host made a new one")
	}

	// A different host at a known address is not trusted without a code.
	stranger, _ := newTestApp(t)
	sInfo, err := stranger.StartHost("stranger")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := guest.Connect(ConnectRequest{Address: "127.0.0.1:" + strconv.Itoa(sInfo.Port), Name: "Ann"}); err == nil {
		t.Fatal("joined an unknown host without a code")
	}
}

func TestSplitInvite(t *testing.T) {
	addr, code := splitInvite(" tcABC#ABCD-EFGH-JKMN-PQRS ")
	if addr != "tcABC" || code != "ABCD-EFGH-JKMN-PQRS" {
		t.Fatalf("got %q %q", addr, code)
	}
	if addr, code := splitInvite("192.168.1.5#x"); addr != "192.168.1.5#x" || code != "" {
		t.Fatalf("LAN address changed: %q %q", addr, code)
	}
}

func TestNormalizeAddress(t *testing.T) {
	cases := map[string]string{
		"192.168.1.5":            "192.168.1.5:47821",
		" 192.168.1.5:9000 ":     "192.168.1.5:9000",
		"https://10.0.0.2:8443/": "10.0.0.2:8443",
		"fd00::1":                "[fd00::1]:47821",
		"[fd00::1]:9":            "[fd00::1]:9",
		"my-mac.local":           "my-mac.local:47821",
	}
	for in, want := range cases {
		got, err := normalizeAddress(in)
		if err != nil || got != want {
			t.Errorf("normalizeAddress(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "host:99999", "host:abc"} {
		if _, err := normalizeAddress(bad); err == nil {
			t.Errorf("normalizeAddress(%q) accepted", bad)
		}
	}
}

func TestUniquePath(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	if uniquePath(p) != p {
		t.Fatal("free path changed")
	}
	os.WriteFile(p, nil, 0o644)
	if got := uniquePath(p); got != filepath.Join(dir, "a (2).txt") {
		t.Fatalf("got %s", got)
	}
}
