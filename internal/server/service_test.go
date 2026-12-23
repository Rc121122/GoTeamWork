package server

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/model"
)

type delivered struct {
	to []string // nil for broadcast
	ev model.Event
}

// recorder is a Publisher that remembers every event.
type recorder struct {
	mu  sync.Mutex
	got []delivered
}

func (r *recorder) Publish(to []string, ev model.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, delivered{to: slices.Clone(to), ev: ev})
}

func (r *recorder) Broadcast(ev model.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, delivered{ev: ev})
}

func (r *recorder) reset() {
	r.mu.Lock()
	r.got = nil
	r.mu.Unlock()
}

// last returns the most recent event of typ, failing the test if none.
func (r *recorder) last(t *testing.T, typ model.EventType) delivered {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.got) - 1; i >= 0; i-- {
		if r.got[i].ev.Type == typ {
			return r.got[i]
		}
	}
	t.Fatalf("no %s event; got %v", typ, r.got)
	return delivered{}
}

func (r *recorder) count(typ model.EventType) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, d := range r.got {
		if d.ev.Type == typ {
			n++
		}
	}
	return n
}

type fixture struct {
	svc     *Service
	rec     *recorder
	clock   time.Time
	removed []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{rec: &recorder{}, clock: time.Unix(1_700_000_000, 0)}
	f.svc = New(f.rec)
	f.svc.now = func() time.Time { return f.clock }
	f.svc.remove = func(p string) error { f.removed = append(f.removed, p); return nil }
	return f
}

func (f *fixture) user(t *testing.T, name string) model.User {
	t.Helper()
	u, err := f.svc.CreateUser(name)
	if err != nil {
		t.Fatal(err)
	}
	f.svc.SetOnline(u.ID, true)
	return u
}

func mustKind(t *testing.T, err, kind error) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("err = %v, want %v", err, kind)
	}
}

func TestCreateUser(t *testing.T) {
	f := newFixture(t)
	u, err := f.svc.CreateUser("  Rick\u202e ")
	if err != nil || u.Name != "Rick" || u.ID == "" {
		t.Fatalf("CreateUser = %+v, %v", u, err)
	}
	if f.rec.last(t, model.EventUserCreated).to != nil {
		t.Fatal("user_created should be broadcast")
	}
	_, err = f.svc.CreateUser("rick")
	mustKind(t, err, ErrConflict)
	_, err = f.svc.CreateUser("   ")
	mustKind(t, err, ErrInvalid)
}

func TestPresence(t *testing.T) {
	f := newFixture(t)
	u, _ := f.svc.CreateUser("A")
	f.svc.SetOnline(u.ID, true)
	f.svc.SetOnline(u.ID, true) // no duplicate event
	if n := f.rec.count(model.EventUserOnline); n != 1 {
		t.Fatalf("user_online sent %d times", n)
	}
	f.svc.SetOnline(u.ID, false)
	got, _ := f.svc.User(u.ID)
	if got.IsOnline || f.rec.count(model.EventUserOffline) != 1 {
		t.Fatal("offline not recorded")
	}
	f.svc.SetOnline("ghost", true) // unknown users are ignored
}

func TestCreateRoomJoinsOwner(t *testing.T) {
	f := newFixture(t)
	a := f.user(t, "A")
	r, err := f.svc.CreateRoom(a.ID, " Team ")
	if err != nil || r.Name != "Team" || r.OwnerID != a.ID || !r.HasMember(a.ID) {
		t.Fatalf("CreateRoom = %+v, %v", r, err)
	}
	got, _ := f.svc.User(a.ID)
	if got.RoomID == nil || *got.RoomID != r.ID {
		t.Fatal("owner not placed in the room")
	}
	unnamed, _ := f.svc.CreateRoom(a.ID, "")
	if unnamed.Name == "" {
		t.Fatal("empty name should get a default")
	}
	old, err := f.svc.Room(r.ID)
	if err == nil && old.HasMember(a.ID) {
		t.Fatal("owner should have left the first room")
	}
}

func TestJoinRequiresApproval(t *testing.T) {
	f := newFixture(t)
	a, b := f.user(t, "A"), f.user(t, "B")
	r, _ := f.svc.CreateRoom(a.ID, "R")

	_, err := f.svc.JoinRoom(b.ID, r.ID)
	mustKind(t, err, ErrForbidden)

	// Approving someone who never asked is refused.
	_, err = f.svc.ApproveJoin(a.ID, b.ID, r.ID)
	mustKind(t, err, ErrConflict)

	if err := f.svc.RequestJoin(b.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	req := f.rec.last(t, model.EventJoinRequest)
	if !slices.Equal(req.to, []string{a.ID}) {
		t.Fatalf("join_request sent to %v", req.to)
	}
	_, err = f.svc.ApproveJoin(b.ID, b.ID, r.ID)
	mustKind(t, err, ErrForbidden)

	room, err := f.svc.ApproveJoin(a.ID, b.ID, r.ID)
	if err != nil || !room.HasMember(b.ID) {
		t.Fatalf("ApproveJoin = %+v, %v", room, err)
	}
	// Once approved, B may rejoin directly after leaving.
	f.svc.LeaveRoom(b.ID)
	if _, err := f.svc.JoinRoom(b.ID, r.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRequestJoinNeedsOnlineOwner(t *testing.T) {
	f := newFixture(t)
	a, b := f.user(t, "A"), f.user(t, "B")
	r, _ := f.svc.CreateRoom(a.ID, "R")
	f.svc.SetOnline(a.ID, false)
	mustKind(t, f.svc.RequestJoin(b.ID, r.ID), ErrConflict)
	mustKind(t, f.svc.RequestJoin(b.ID, "room_x"), ErrNotFound)
}

func TestRejectJoin(t *testing.T) {
	f := newFixture(t)
	a, b := f.user(t, "A"), f.user(t, "B")
	r, _ := f.svc.CreateRoom(a.ID, "R")
	f.svc.RequestJoin(b.ID, r.ID)
	mustKind(t, f.svc.RejectJoin(b.ID, b.ID, r.ID), ErrForbidden)
	if err := f.svc.RejectJoin(a.ID, b.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.ApproveJoin(a.ID, b.ID, r.ID)
	mustKind(t, err, ErrConflict)
}

func TestLeaveTransfersOwnershipAndDeletesEmptyRoom(t *testing.T) {
	f := newFixture(t)
	a, b := f.user(t, "A"), f.user(t, "B")
	r, _ := f.svc.CreateRoom(a.ID, "R")
	f.svc.RequestJoin(b.ID, r.ID)
	f.svc.ApproveJoin(a.ID, b.ID, r.ID)

	e, _ := f.svc.Post(b.ID, r.ID, &model.Files{Entries: []model.FileEntry{{Name: "x"}}})
	f.svc.AttachContent(b.ID, e.ID, Content{Path: "/tmp/stored"})

	if err := f.svc.LeaveRoom(a.ID); err != nil {
		t.Fatal(err)
	}
	room, _ := f.svc.Room(r.ID)
	if room.OwnerID != b.ID {
		t.Fatalf("owner = %s, want %s", room.OwnerID, b.ID)
	}
	left := f.rec.last(t, model.EventUserLeft)
	if !slices.Contains(left.to, a.ID) || !slices.Contains(left.to, b.ID) {
		t.Fatalf("user_left sent to %v", left.to)
	}

	f.svc.LeaveRoom(b.ID)
	_, err := f.svc.Room(r.ID)
	mustKind(t, err, ErrNotFound)
	f.rec.last(t, model.EventRoomDeleted)
	if !slices.Contains(f.removed, "/tmp/stored") {
		t.Fatal("stored file of deleted room not removed")
	}
	mustKind(t, f.svc.LeaveRoom(b.ID), ErrConflict)
}

func TestInviteFlowNewRoom(t *testing.T) {
	f := newFixture(t)
	a, b := f.user(t, "A"), f.user(t, "B")

	inv, err := f.svc.Invite(a.ID, b.ID, "")
	if err != nil || inv.Message == "" || inv.RoomID != "" {
		t.Fatalf("Invite = %+v, %v", inv, err)
	}
	if got := f.rec.last(t, model.EventUserInvited); !slices.Equal(got.to, []string{b.ID}) {
		t.Fatalf("invite sent to %v", got.to)
	}
	_, err = f.svc.AcceptInvite(inv.ID, a.ID)
	mustKind(t, err, ErrForbidden)

	r, err := f.svc.AcceptInvite(inv.ID, b.ID)
	if err != nil || !r.HasMember(a.ID) || !r.HasMember(b.ID) || r.OwnerID != a.ID {
		t.Fatalf("AcceptInvite = %+v, %v", r, err)
	}
	_, err = f.svc.AcceptInvite(inv.ID, b.ID)
	mustKind(t, err, ErrNotFound) // invites are single-use
}

func TestInviteIntoExistingRoom(t *testing.T) {
	f := newFixture(t)
	a, b := f.user(t, "A"), f.user(t, "B")
	r, _ := f.svc.CreateRoom(a.ID, "R")
	inv, _ := f.svc.Invite(a.ID, b.ID, "join us")
	if inv.RoomID != r.ID || inv.RoomName != "R" || inv.Message != "join us" {
		t.Fatalf("invite = %+v", inv)
	}
	got, err := f.svc.AcceptInvite(inv.ID, b.ID)
	if err != nil || got.ID != r.ID || !got.HasMember(b.ID) {
		t.Fatalf("AcceptInvite = %+v, %v", got, err)
	}
}

func TestInviteRules(t *testing.T) {
	f := newFixture(t)
	a, b, c := f.user(t, "A"), f.user(t, "B"), f.user(t, "C")
	_, err := f.svc.Invite(a.ID, a.ID, "")
	mustKind(t, err, ErrInvalid)

	f.svc.CreateRoom(c.ID, "C's")
	_, err = f.svc.Invite(a.ID, c.ID, "")
	mustKind(t, err, ErrConflict) // already in a room

	f.svc.SetOnline(b.ID, false)
	_, err = f.svc.Invite(a.ID, b.ID, "")
	mustKind(t, err, ErrConflict) // offline
}

func TestInviteExpiresAndDecline(t *testing.T) {
	f := newFixture(t)
	a, b := f.user(t, "A"), f.user(t, "B")
	inv, _ := f.svc.Invite(a.ID, b.ID, "")
	f.clock = f.clock.Add(InviteTTL + time.Second)
	_, err := f.svc.AcceptInvite(inv.ID, b.ID)
	mustKind(t, err, ErrConflict)

	f.clock = f.clock.Add(time.Minute)
	inv2, _ := f.svc.Invite(a.ID, b.ID, "")
	if err := f.svc.DeclineInvite(inv2.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.rec.last(t, model.EventInviteDeclined); !slices.Equal(got.to, []string{a.ID}) {
		t.Fatalf("decline sent to %v", got.to)
	}

	inv3, _ := f.svc.Invite(a.ID, b.ID, "")
	f.clock = f.clock.Add(InviteTTL + time.Second)
	f.svc.Cleanup()
	_, err = f.svc.AcceptInvite(inv3.ID, b.ID)
	mustKind(t, err, ErrNotFound)
}

func TestPostAndTimeline(t *testing.T) {
	f := newFixture(t)
	a, b, outsider := f.user(t, "A"), f.user(t, "B"), f.user(t, "Out")
	r, _ := f.svc.CreateRoom(a.ID, "R")
	f.svc.RequestJoin(b.ID, r.ID)
	f.svc.ApproveJoin(a.ID, b.ID, r.ID)
	f.rec.reset()

	e, err := f.svc.Post(a.ID, r.ID, &model.Chat{Text: " hello "})
	if err != nil || e.Body.(*model.Chat).Text != "hello" || e.UserName != "A" {
		t.Fatalf("Post = %+v, %v", e, err)
	}
	if got := f.rec.last(t, model.EventEntryAdded); !slices.Equal(got.to, []string{b.ID}) {
		t.Fatalf("entry_added sent to %v, want only the other member", got.to)
	}

	_, err = f.svc.Post(a.ID, r.ID, &model.Chat{Text: "  "})
	mustKind(t, err, ErrInvalid)
	_, err = f.svc.Post(outsider.ID, r.ID, &model.Chat{Text: "hi"})
	mustKind(t, err, ErrForbidden)
	_, err = f.svc.Post(a.ID, r.ID, nil)
	mustKind(t, err, ErrInvalid)

	second, _ := f.svc.Post(b.ID, r.ID, &model.Text{Text: "\tcode"})
	all, err := f.svc.Timeline(b.ID, r.ID, "")
	if err != nil || len(all) != 2 {
		t.Fatalf("Timeline = %d, %v", len(all), err)
	}
	after, _ := f.svc.Timeline(b.ID, r.ID, e.Hash)
	if len(after) != 1 || after[0].ID != second.ID {
		t.Fatalf("Timeline after = %+v", after)
	}
	_, err = f.svc.Timeline(outsider.ID, r.ID, "")
	mustKind(t, err, ErrForbidden)
}

func TestFileContentLifecycle(t *testing.T) {
	f := newFixture(t)
	a, b, outsider := f.user(t, "A"), f.user(t, "B"), f.user(t, "Out")
	r, _ := f.svc.CreateRoom(a.ID, "R")
	f.svc.RequestJoin(b.ID, r.ID)
	f.svc.ApproveJoin(a.ID, b.ID, r.ID)

	e, err := f.svc.Post(a.ID, r.ID, &model.Files{
		Entries: []model.FileEntry{{Name: "/Users/a/secret/report.pdf", Size: 10}},
		Status:  model.FileReady, // a client cannot claim this
	})
	if err != nil {
		t.Fatal(err)
	}
	files := e.Body.(*model.Files)
	if files.Status != model.FilePending || files.Entries[0].Name != "report.pdf" {
		t.Fatalf("files not normalised: %+v", files)
	}

	_, _, err = f.svc.ContentFor(b.ID, e.ID)
	mustKind(t, err, ErrConflict) // not uploaded yet

	_, err = f.svc.AttachContent(b.ID, e.ID, Content{Path: "/x"})
	mustKind(t, err, ErrForbidden) // only the sharer
	mustKind(t, f.svc.CheckUploader(b.ID, e.ID), ErrForbidden)
	mustKind(t, f.svc.CheckUploader(a.ID, "nope"), ErrNotFound)
	if err := f.svc.CheckUploader(a.ID, e.ID); err != nil {
		t.Fatal(err)
	}

	got, err := f.svc.AttachContent(a.ID, e.ID, Content{Path: "/store/1", Encoding: "frames", Size: 7})
	if err != nil {
		t.Fatal(err)
	}
	gf := got.Body.(*model.Files)
	if gf.Status != model.FileReady || gf.Encoding != "frames" || gf.StoredSize != 7 {
		t.Fatalf("after attach: %+v", gf)
	}
	upd := f.rec.last(t, model.EventEntryUpdated)
	if !slices.Contains(upd.to, a.ID) || !slices.Contains(upd.to, b.ID) {
		t.Fatalf("entry_updated sent to %v", upd.to)
	}

	c, entry, err := f.svc.ContentFor(b.ID, e.ID)
	if err != nil || c.Path != "/store/1" || entry.ID != e.ID {
		t.Fatalf("ContentFor = %+v, %v", c, err)
	}
	_, _, err = f.svc.ContentFor(outsider.ID, e.ID)
	mustKind(t, err, ErrForbidden)

	// Re-attaching replaces and removes the old file.
	f.svc.AttachContent(a.ID, e.ID, Content{Path: "/store/2"})
	if !slices.Contains(f.removed, "/store/1") {
		t.Fatal("replaced content not removed")
	}

	chat, _ := f.svc.Post(a.ID, r.ID, &model.Chat{Text: "x"})
	_, err = f.svc.AttachContent(a.ID, chat.ID, Content{Path: "/y"})
	mustKind(t, err, ErrInvalid)
}

func TestFailContent(t *testing.T) {
	f := newFixture(t)
	a := f.user(t, "A")
	r, _ := f.svc.CreateRoom(a.ID, "R")
	e, _ := f.svc.Post(a.ID, r.ID, &model.Files{Entries: []model.FileEntry{{Name: "x"}}})
	got, err := f.svc.FailContent(a.ID, e.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if fb := got.Body.(*model.Files); fb.Status != model.FileFailed || fb.Error == "" {
		t.Fatalf("after fail: %+v", fb)
	}
}

func TestTrimmedEntriesReleaseContent(t *testing.T) {
	f := newFixture(t)
	f.svc.history.MaxEntries = 1
	a := f.user(t, "A")
	r, _ := f.svc.CreateRoom(a.ID, "R")
	e, _ := f.svc.Post(a.ID, r.ID, &model.Files{Entries: []model.FileEntry{{Name: "x"}}})
	f.svc.AttachContent(a.ID, e.ID, Content{Path: "/old"})
	f.svc.Post(a.ID, r.ID, &model.Chat{Text: "push it out"})
	if !slices.Contains(f.removed, "/old") || len(f.svc.StoredFiles()) != 0 {
		t.Fatalf("trimmed content kept: removed=%v stored=%v", f.removed, f.svc.StoredFiles())
	}
}

func TestReturnedRoomsAreCopies(t *testing.T) {
	f := newFixture(t)
	a := f.user(t, "A")
	r, _ := f.svc.CreateRoom(a.ID, "R")
	r.UserIDs[0] = "hacked"
	rooms := f.svc.Rooms()
	rooms[0].UserIDs = append(rooms[0].UserIDs, "hacked")
	got, _ := f.svc.Room(r.ID)
	if !slices.Equal(got.UserIDs, []string{a.ID}) {
		t.Fatalf("internal state changed through a returned value: %v", got.UserIDs)
	}
}

func TestConcurrentUse(t *testing.T) {
	f := newFixture(t)
	f.svc.now = time.Now
	owner := f.user(t, "Owner")
	r, _ := f.svc.CreateRoom(owner.ID, "R")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			u, err := f.svc.CreateUser("user" + string(rune('a'+i)))
			if err != nil {
				t.Error(err)
				return
			}
			f.svc.SetOnline(u.ID, true)
			f.svc.RequestJoin(u.ID, r.ID)
			f.svc.ApproveJoin(owner.ID, u.ID, r.ID)
			for j := 0; j < 20; j++ {
				f.svc.Post(u.ID, r.ID, &model.Chat{Text: "hi"})
				f.svc.Timeline(u.ID, r.ID, "")
				f.svc.Users()
				f.svc.Rooms()
			}
			f.svc.LeaveRoom(u.ID)
		}(i)
	}
	wg.Wait()
}

func TestRetract(t *testing.T) {
	f := newFixture(t)
	a, b := f.user(t, "A"), f.user(t, "B")
	r, _ := f.svc.CreateRoom(a.ID, "R")
	f.svc.RequestJoin(b.ID, r.ID)
	f.svc.ApproveJoin(a.ID, b.ID, r.ID)

	files, _ := f.svc.Post(a.ID, r.ID, &model.Files{Entries: []model.FileEntry{{Name: "x"}}})
	f.svc.AttachContent(a.ID, files.ID, Content{Path: "/tmp/secret"})
	chat, _ := f.svc.Post(a.ID, r.ID, &model.Chat{Text: "hi"})

	_, err := f.svc.Retract(b.ID, files.ID)
	mustKind(t, err, ErrForbidden)
	_, err = f.svc.Retract(a.ID, chat.ID)
	mustKind(t, err, ErrInvalid)

	f.rec.reset()
	e, err := f.svc.Retract(a.ID, files.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rm, ok := e.Body.(*model.Removed); !ok || rm.Was != model.KindFiles {
		t.Fatalf("body = %#v, want Removed{files}", e.Body)
	}
	if !slices.Contains(f.removed, "/tmp/secret") {
		t.Fatal("stored content was not deleted")
	}
	if got := f.rec.last(t, model.EventEntryUpdated); !slices.Contains(got.to, b.ID) {
		t.Fatalf("entry_updated sent to %v", got.to)
	}
	if _, _, err := f.svc.ContentFor(b.ID, files.ID); err == nil {
		t.Fatal("content still served after removal")
	}
	// Clients may never post a removed body themselves.
	_, err = f.svc.Post(a.ID, r.ID, &model.Removed{Was: model.KindText})
	mustKind(t, err, ErrInvalid)
}
