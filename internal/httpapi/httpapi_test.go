package httpapi_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/auth"
	"github.com/Rc121122/GoTeamWork/internal/client"
	"github.com/Rc121122/GoTeamWork/internal/httpapi"
	"github.com/Rc121122/GoTeamWork/internal/model"
	"github.com/Rc121122/GoTeamWork/internal/realtime"
	"github.com/Rc121122/GoTeamWork/internal/server"
	"github.com/Rc121122/GoTeamWork/internal/transfer"
)

type host struct {
	url     string
	svc     *server.Service
	storage string
}

func newHost(t *testing.T, admit func(string) error) *host {
	t.Helper()
	hub := realtime.NewHub()
	svc := server.New(hub)
	hub.OnConnect = func(id string) { svc.SetOnline(id, true) }
	hub.OnDisconnect = func(id string) { svc.SetOnline(id, false) }
	tokens, err := auth.NewRandom()
	if err != nil {
		t.Fatal(err)
	}
	storage := t.TempDir()
	h := httpapi.New(httpapi.Config{
		Service: svc, Tokens: tokens, Hub: hub, StorageDir: storage, Admit: admit, LiveStartWait: 200 * time.Millisecond,
		Info: model.ServerInfo{App: model.AppName, Name: "test", Protocol: model.ProtocolVersion},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(func() { hub.Close(); srv.Close() })
	return &host{url: srv.URL, svc: svc, storage: storage}
}

// member is a connected client with its event stream.
type member struct {
	*client.Client
	user   model.User
	events chan client.RawEvent
}

func (h *host) join(t *testing.T, name string) *member {
	t.Helper()
	ctx := context.Background()
	c := client.New(h.url, nil)
	s, err := c.Register(ctx, name, "")
	if err != nil {
		t.Fatal(err)
	}
	m := &member{Client: c, user: s.User, events: make(chan client.RawEvent, 64)}
	sctx, cancel := context.WithCancel(ctx)
	go c.Events(sctx, func(ev client.RawEvent) { m.events <- ev })
	t.Cleanup(cancel)
	m.expect(t, model.EventConnected)
	return m
}

// expect waits for the next event of typ, skipping others.
func (m *member) expect(t *testing.T, typ model.EventType) client.RawEvent {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case ev := <-m.events:
			if ev.Type == typ {
				return ev
			}
		case <-timeout:
			t.Fatalf("%s: no %s event", m.user.Name, typ)
		}
	}
}

func status(t *testing.T, err error, want int) {
	t.Helper()
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != want {
		t.Fatalf("err = %v, want HTTP %d", err, want)
	}
}

func TestInfoIsPublicEverythingElseNeedsToken(t *testing.T) {
	h := newHost(t, nil)
	c := client.New(h.url, nil)
	info, err := c.Info(context.Background())
	if err != nil || info.App != model.AppName || info.Protocol != model.ProtocolVersion {
		t.Fatalf("Info = %+v, %v", info, err)
	}
	_, err = c.Users(context.Background())
	status(t, err, http.StatusUnauthorized)
	c.SetToken("forged.token.value")
	_, err = c.Rooms(context.Background())
	status(t, err, http.StatusUnauthorized)
}

func TestJoinSecretGatesRegistration(t *testing.T) {
	h := newHost(t, func(s string) error {
		if s != "letmein" {
			return errors.New("no")
		}
		return nil
	})
	c := client.New(h.url, nil)
	_, err := c.Register(context.Background(), "A", "wrong")
	status(t, err, http.StatusForbidden)
	if _, err := c.Register(context.Background(), "A", "letmein"); err != nil {
		t.Fatal(err)
	}
}

func TestRoomChatAndEvents(t *testing.T) {
	h := newHost(t, nil)
	ctx := context.Background()
	a, b := h.join(t, "Alice"), h.join(t, "Bob")

	room, err := a.CreateRoom(ctx, "Team")
	if err != nil || !room.HasMember(a.user.ID) {
		t.Fatalf("CreateRoom = %+v, %v", room, err)
	}
	b.expect(t, model.EventRoomCreated)

	_, err = b.JoinRoom(ctx, room.ID)
	status(t, err, http.StatusForbidden)

	if err := b.RequestJoin(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	var req model.JoinRequestPayload
	a.expect(t, model.EventJoinRequest).Decode(&req)
	if req.RequesterID != b.user.ID {
		t.Fatalf("join request = %+v", req)
	}
	if _, err := a.ApproveJoin(ctx, room.ID, b.user.ID); err != nil {
		t.Fatal(err)
	}
	b.expect(t, model.EventUserJoined)

	sent, err := a.Post(ctx, room.ID, &model.Chat{Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	var got model.Entry
	if err := b.expect(t, model.EventEntryAdded).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.ID != sent.ID || got.Body.(*model.Chat).Text != "hello" {
		t.Fatalf("b got %+v", got)
	}

	tl, err := b.Timeline(ctx, room.ID, "")
	if err != nil || len(tl) != 1 {
		t.Fatalf("Timeline = %+v, %v", tl, err)
	}

	outsider := h.join(t, "Eve")
	_, err = outsider.Timeline(ctx, room.ID, "")
	status(t, err, http.StatusForbidden)
	_, err = outsider.Post(ctx, room.ID, &model.Chat{Text: "spam"})
	status(t, err, http.StatusForbidden)
}

func TestInviteFlow(t *testing.T) {
	h := newHost(t, nil)
	ctx := context.Background()
	a, b := h.join(t, "A"), h.join(t, "B")
	inv, err := a.Invite(ctx, b.user.ID, "come")
	if err != nil {
		t.Fatal(err)
	}
	var got model.Invite
	b.expect(t, model.EventUserInvited).Decode(&got)
	if got.ID != inv.ID || got.Message != "come" {
		t.Fatalf("invite event = %+v", got)
	}
	room, err := b.AcceptInvite(ctx, inv.ID)
	if err != nil || !room.HasMember(a.user.ID) || !room.HasMember(b.user.ID) {
		t.Fatalf("AcceptInvite = %+v, %v", room, err)
	}
	_, err = a.Invite(ctx, b.user.ID, "")
	status(t, err, http.StatusConflict) // b is already in a room
}

func TestFileShareRoundTrip(t *testing.T) {
	h := newHost(t, nil)
	ctx := context.Background()
	a, b := h.join(t, "A"), h.join(t, "B")
	room, _ := a.CreateRoom(ctx, "R")
	b.RequestJoin(ctx, room.ID)
	a.ApproveJoin(ctx, room.ID, b.user.ID)

	src := t.TempDir()
	content := bytes.Repeat([]byte("shared file content\n"), 5000)
	os.MkdirAll(filepath.Join(src, "docs"), 0o755)
	os.WriteFile(filepath.Join(src, "docs", "a.txt"), content, 0o644)
	paths := []string{filepath.Join(src, "docs")}

	entries, total, err := transfer.Scan(paths)
	if err != nil {
		t.Fatal(err)
	}
	e, err := a.Post(ctx, room.ID, &model.Files{Entries: entries})
	if err != nil {
		t.Fatal(err)
	}

	// Bob cannot upload into Alice's share.
	_, err = b.Upload(ctx, e.ID, "", strings.NewReader("evil"))
	status(t, err, http.StatusForbidden)
	_, err = b.Download(ctx, e.ID)
	status(t, err, http.StatusConflict) // not ready yet

	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(transfer.Pack(ctx, pw, paths, transfer.Frames, total, nil)) }()
	up, err := a.Upload(ctx, e.ID, transfer.Frames, pr)
	if err != nil {
		t.Fatal(err)
	}
	f := up.Body.(*model.Files)
	if f.Status != model.FileReady || f.Encoding != transfer.Frames || f.StoredSize >= int64(len(content)) {
		t.Fatalf("after upload: %+v", f)
	}
	b.expect(t, model.EventEntryUpdated)

	dl, err := b.Download(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer dl.Close()
	dest := t.TempDir()
	top, err := transfer.Unpack(ctx, dl, dl.Encoding, dest, dl.RawSize, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dest, "docs", "a.txt"))
	if len(top) != 1 || !bytes.Equal(got, content) {
		t.Fatalf("download mismatch: top=%v len=%d", top, len(got))
	}

	outsider := h.join(t, "Eve")
	_, err = outsider.Download(ctx, e.ID)
	status(t, err, http.StatusForbidden)

	// Leaving empties the room, which deletes the stored content.
	b.Leave(ctx)
	a.Leave(ctx)
	if files, _ := os.ReadDir(h.storage); len(files) != 0 {
		t.Fatalf("storage not cleaned: %v", files)
	}
}

func TestUploadRejectsUnknownEncodingAndBadJSON(t *testing.T) {
	h := newHost(t, nil)
	ctx := context.Background()
	a := h.join(t, "A")
	room, _ := a.CreateRoom(ctx, "R")
	e, _ := a.Post(ctx, room.ID, &model.Files{Entries: []model.FileEntry{{Name: "x", Size: 1}}})
	_, err := a.Upload(ctx, e.ID, "brotli", strings.NewReader("x"))
	status(t, err, http.StatusBadRequest)

	_, err = a.Post(ctx, room.ID, &model.Image{PNG: []byte("not a png")})
	status(t, err, http.StatusBadRequest)
}

func TestPresenceViaEvents(t *testing.T) {
	h := newHost(t, nil)
	a := h.join(t, "A")
	ctx, cancel := context.WithCancel(context.Background())
	c := client.New(h.url, nil)
	s, _ := c.Register(ctx, "B", "")
	go c.Events(ctx, func(client.RawEvent) {})
	for {
		var p model.PresencePayload
		a.expect(t, model.EventUserOnline).Decode(&p)
		if p.UserID == s.User.ID {
			break
		}
	}
	cancel()
	var p model.PresencePayload
	a.expect(t, model.EventUserOffline).Decode(&p)
	if p.UserID != s.User.ID {
		t.Fatalf("offline = %+v", p)
	}
}

// slowPipe feeds data in pieces, pausing between them, like a sharer on a
// slow network. If failAt > 0 it breaks off after that many bytes.
func slowPipe(data []byte, piece int, pause time.Duration, failAt int) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		for off := 0; off < len(data); off += piece {
			if failAt > 0 && off >= failAt {
				pw.CloseWithError(errors.New("sharer went away"))
				return
			}
			if _, err := pw.Write(data[off:min(off+piece, len(data))]); err != nil {
				return
			}
			time.Sleep(pause)
		}
		pw.Close()
	}()
	return pr
}

func liveSetup(t *testing.T) (*member, *member, model.Entry, []byte) {
	t.Helper()
	h := newHost(t, nil)
	ctx := context.Background()
	a, b := h.join(t, "A"), h.join(t, "B")
	room, _ := a.CreateRoom(ctx, "R")
	b.RequestJoin(ctx, room.ID)
	a.ApproveJoin(ctx, room.ID, b.user.ID)

	src := filepath.Join(t.TempDir(), "notes.log")
	var text bytes.Buffer
	for i := 0; text.Len() < 3<<20; i++ {
		text.WriteString("line " + strings.Repeat("x", i%40) + "\n")
	}
	os.WriteFile(src, text.Bytes(), 0o644)
	entries, _, _ := transfer.Scan([]string{src})
	e, err := a.Post(ctx, room.ID, &model.Files{Entries: entries})
	if err != nil {
		t.Fatal(err)
	}
	var wire bytes.Buffer
	if err := transfer.Pack(ctx, &wire, []string{src}, transfer.Frames, 0, nil); err != nil {
		t.Fatal(err)
	}
	return a, b, e, wire.Bytes()
}

func TestLiveDownloadWhileUploading(t *testing.T) {
	a, b, e, wire := liveSetup(t)
	ctx := context.Background()

	upErr := make(chan error, 1)
	go func() {
		_, err := a.Upload(ctx, e.ID, transfer.Frames, slowPipe(wire, 32<<10, 10*time.Millisecond, 0))
		upErr <- err
	}()

	// Bob asks right away; the host waits for the upload to start, then
	// streams it as it arrives.
	dl, err := b.Download(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer dl.Close()
	if !dl.Live || dl.RawSize == 0 {
		t.Fatalf("download = %+v, want a live stream with the raw size", dl)
	}
	got, err := io.ReadAll(dl)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, wire) {
		t.Fatalf("live stream differs: %d bytes, want %d", len(got), len(wire))
	}
	if err := <-upErr; err != nil {
		t.Fatal(err)
	}

	// Later downloads read the stored copy.
	dl2, err := b.Download(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer dl2.Close()
	if dl2.Live || dl2.Size != int64(len(wire)) {
		t.Fatalf("second download = %+v", dl2)
	}
}

func TestLiveDownloadSeesBrokenUpload(t *testing.T) {
	a, b, e, wire := liveSetup(t)
	ctx := context.Background()

	go a.Upload(ctx, e.ID, transfer.Frames, slowPipe(wire, 32<<10, 5*time.Millisecond, len(wire)/2))
	dl, err := b.Download(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer dl.Close()
	_, err = transfer.Unpack(ctx, dl, dl.Encoding, t.TempDir(), dl.RawSize, nil)
	if err == nil {
		t.Fatal("a broken upload looked like a finished download")
	}
}
