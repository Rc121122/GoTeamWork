// Package server is the host's core: users, rooms, invites, chat and shared
// clipboard items. It knows nothing about HTTP, WebSockets or Wails, so every
// rule here can be unit-tested directly.
//
// Callers identify the acting user by ID; the transport layer (httpapi) is
// responsible for proving that ID with a token. Every method that reads or
// changes room data checks membership itself, so a handler cannot forget to.
package server

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/history"
	"github.com/Rc121122/GoTeamWork/internal/model"
)

// Errors returned by Service. Use errors.Is to classify them; the message
// after the colon is safe to show to the user.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
	ErrConflict  = errors.New("conflict")
	ErrInvalid   = errors.New("invalid request")
)

func errf(kind error, format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{kind}, args...)...)
}

// InviteTTL is how long an invitation can be accepted.
const InviteTTL = 30 * time.Second

// Publisher delivers real-time events. The realtime.Hub implements it; tests
// use a recorder. Implementations must not block.
type Publisher interface {
	Publish(userIDs []string, ev model.Event)
	Broadcast(ev model.Event)
}

// Content is the stored upload behind a Files entry, on the host's disk.
type Content struct {
	Path     string // where the host stored the stream
	Encoding string // "frames" or "" (plain tar), as uploaded
	Size     int64  // bytes on disk
}

// Service holds all host state. The zero value is not usable; call New.
type Service struct {
	mu       sync.Mutex
	users    map[string]*model.User
	rooms    map[string]*model.Room
	invites  map[string]*model.Invite
	requests map[string]map[string]bool // roomID -> requester IDs
	content  map[string]Content         // opID -> stored file
	counters map[string]int

	history *history.Pool
	pub     Publisher
	now     func() time.Time
	remove  func(string) error
}

// New returns an empty Service that sends events through pub.
func New(pub Publisher) *Service {
	return &Service{
		users:    map[string]*model.User{},
		rooms:    map[string]*model.Room{},
		invites:  map[string]*model.Invite{},
		requests: map[string]map[string]bool{},
		content:  map[string]Content{},
		counters: map[string]int{},
		history:  history.New(),
		pub:      pub,
		now:      time.Now,
		remove:   os.Remove,
	}
}

// outbox collects events while the lock is held; they are sent after it is
// released so a slow or re-entrant publisher can never deadlock the service.
type outbox struct {
	to        [][]string
	events    []model.Event
	broadcast []model.Event
}

func (o *outbox) send(to []string, typ model.EventType, data any) {
	o.to = append(o.to, slices.Clone(to))
	o.events = append(o.events, model.Event{Type: typ, Data: data})
}

func (o *outbox) all(typ model.EventType, data any) {
	o.broadcast = append(o.broadcast, model.Event{Type: typ, Data: data})
}

func (s *Service) flush(o *outbox) {
	if s.pub == nil {
		return
	}
	ts := s.now().Unix()
	for i, ev := range o.events {
		ev.Timestamp = ts
		s.pub.Publish(o.to[i], ev)
	}
	for _, ev := range o.broadcast {
		ev.Timestamp = ts
		s.pub.Broadcast(ev)
	}
}

func (s *Service) nextID(prefix string) string {
	s.counters[prefix]++
	return fmt.Sprintf("%s_%d", prefix, s.counters[prefix])
}

// --- users ---------------------------------------------------------------

// CreateUser registers a new user. Names are sanitised and must be unique
// (case-insensitive, so "Rick" and "rick" cannot impersonate each other).
func (s *Service) CreateUser(name string) (model.User, error) {
	clean := model.CleanUserName(name)
	if clean == "" {
		return model.User{}, errf(ErrInvalid, "name is required")
	}
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, u := range s.users {
		if strings.EqualFold(u.Name, clean) {
			return model.User{}, errf(ErrConflict, "username %q is already taken", clean)
		}
	}
	u := &model.User{ID: s.nextID("user"), Name: clean}
	s.users[u.ID] = u
	o.all(model.EventUserCreated, u.Clone())
	return u.Clone(), nil
}

// User returns one user.
func (s *Service) User(id string) (model.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	if !ok {
		return model.User{}, errf(ErrNotFound, "user not found")
	}
	return u.Clone(), nil
}

// Users returns all users sorted by name.
func (s *Service) Users() []model.User {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.User, 0, len(s.users))
	for _, u := range s.users {
		out = append(out, u.Clone())
	}
	slices.SortFunc(out, func(a, b model.User) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// SetOnline records whether a user has a live event stream and tells
// everyone. The realtime hub calls it on connect and disconnect.
func (s *Service) SetOnline(userID string, online bool) {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[userID]
	if !ok || u.IsOnline == online {
		return
	}
	u.IsOnline = online
	typ := model.EventUserOffline
	if online {
		typ = model.EventUserOnline
	}
	o.all(typ, model.PresencePayload{UserID: u.ID, UserName: u.Name})
}

// --- rooms ---------------------------------------------------------------

// Rooms returns all rooms sorted by name.
func (s *Service) Rooms() []model.Room {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.Room, 0, len(s.rooms))
	for _, r := range s.rooms {
		out = append(out, r.Clone())
	}
	slices.SortFunc(out, func(a, b model.Room) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Room returns one room.
func (s *Service) Room(id string) (model.Room, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[id]
	if !ok {
		return model.Room{}, errf(ErrNotFound, "room not found")
	}
	return r.Clone(), nil
}

// CreateRoom creates a room owned by ownerID and puts the owner in it,
// leaving any room they were in.
func (s *Service) CreateRoom(ownerID, name string) (model.Room, error) {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	owner, ok := s.users[ownerID]
	if !ok {
		return model.Room{}, errf(ErrNotFound, "user not found")
	}
	room := s.newRoomLocked(owner, model.CleanRoomName(name))
	o.all(model.EventRoomCreated, room.Clone())
	s.joinLocked(&o, owner, room)
	return room.Clone(), nil
}

func (s *Service) newRoomLocked(owner *model.User, name string) *model.Room {
	id := s.nextID("room")
	if name == "" {
		name = fmt.Sprintf("Room %d", s.counters["room"])
	}
	r := &model.Room{ID: id, Name: name, OwnerID: owner.ID, UserIDs: []string{}, ApprovedUserIDs: []string{owner.ID}}
	s.rooms[id] = r
	return r
}

// JoinRoom puts userID in roomID. The owner and approved users may join
// directly; anyone else must use RequestJoin first.
func (s *Service) JoinRoom(userID, roomID string) (model.Room, error) {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	u, ok := s.users[userID]
	if !ok {
		return model.Room{}, errf(ErrNotFound, "user not found")
	}
	r, ok := s.rooms[roomID]
	if !ok {
		return model.Room{}, errf(ErrNotFound, "room not found")
	}
	if r.OwnerID != userID && !slices.Contains(r.ApprovedUserIDs, userID) {
		return model.Room{}, errf(ErrForbidden, "ask the room owner to let you in first")
	}
	s.joinLocked(&o, u, r)
	return r.Clone(), nil
}

// joinLocked moves u into r, leaving any other room first.
func (s *Service) joinLocked(o *outbox, u *model.User, r *model.Room) {
	if u.RoomID != nil && *u.RoomID == r.ID {
		return
	}
	if u.RoomID != nil {
		s.leaveLocked(o, u)
	}
	r.UserIDs = append(r.UserIDs, u.ID)
	id := r.ID
	u.RoomID = &id
	delete(s.requests[r.ID], u.ID)

	o.send(r.UserIDs, model.EventUserJoined, model.MembershipPayload{
		RoomID: r.ID, RoomName: r.Name, UserID: u.ID, UserName: u.Name, OwnerID: r.OwnerID,
	})
	o.all(model.EventRoomUpdated, r.Clone())
}

// LeaveRoom takes userID out of their room. If the owner leaves, the longest
// standing member becomes owner. An empty room is deleted with its history
// and stored files.
func (s *Service) LeaveRoom(userID string) error {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	u, ok := s.users[userID]
	if !ok {
		return errf(ErrNotFound, "user not found")
	}
	if u.RoomID == nil {
		return errf(ErrConflict, "you are not in a room")
	}
	s.leaveLocked(&o, u)
	return nil
}

func (s *Service) leaveLocked(o *outbox, u *model.User) {
	r, ok := s.rooms[*u.RoomID]
	u.RoomID = nil
	if !ok {
		return
	}
	r.UserIDs = slices.DeleteFunc(r.UserIDs, func(id string) bool { return id == u.ID })
	if r.OwnerID == u.ID && len(r.UserIDs) > 0 {
		r.OwnerID = r.UserIDs[0]
		if !slices.Contains(r.ApprovedUserIDs, r.OwnerID) {
			r.ApprovedUserIDs = append(r.ApprovedUserIDs, r.OwnerID)
		}
	}
	payload := model.MembershipPayload{RoomID: r.ID, RoomName: r.Name, UserID: u.ID, UserName: u.Name, OwnerID: r.OwnerID}
	o.send(append(slices.Clone(r.UserIDs), u.ID), model.EventUserLeft, payload)

	if len(r.UserIDs) == 0 {
		s.deleteRoomLocked(o, r)
		return
	}
	o.all(model.EventRoomUpdated, r.Clone())
}

func (s *Service) deleteRoomLocked(o *outbox, r *model.Room) {
	delete(s.rooms, r.ID)
	delete(s.requests, r.ID)
	for id, inv := range s.invites {
		if inv.RoomID == r.ID {
			delete(s.invites, id)
		}
	}
	for _, e := range s.history.DropRoom(r.ID) {
		s.releaseLocked(e.ID)
	}
	o.all(model.EventRoomDeleted, model.RoomRef{RoomID: r.ID, RoomName: r.Name})
}

// RequestJoin asks the owner of roomID to let userID in.
func (s *Service) RequestJoin(userID, roomID string) error {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	u, ok := s.users[userID]
	if !ok {
		return errf(ErrNotFound, "user not found")
	}
	r, ok := s.rooms[roomID]
	if !ok {
		return errf(ErrNotFound, "room not found")
	}
	if slices.Contains(r.UserIDs, userID) {
		return errf(ErrConflict, "you are already in this room")
	}
	owner, ok := s.users[r.OwnerID]
	if !ok || !owner.IsOnline {
		return errf(ErrConflict, "the room owner is offline")
	}
	if s.requests[roomID] == nil {
		s.requests[roomID] = map[string]bool{}
	}
	s.requests[roomID][userID] = true
	o.send([]string{r.OwnerID}, model.EventJoinRequest, model.JoinRequestPayload{
		RoomID: r.ID, RoomName: r.Name, RequesterID: u.ID, RequesterName: u.Name,
	})
	return nil
}

// ApproveJoin lets the owner admit someone who asked to join. Approving
// someone who never asked is refused, so an owner cannot pull people in.
func (s *Service) ApproveJoin(ownerID, requesterID, roomID string) (model.Room, error) {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	r, ok := s.rooms[roomID]
	if !ok {
		return model.Room{}, errf(ErrNotFound, "room not found")
	}
	if r.OwnerID != ownerID {
		return model.Room{}, errf(ErrForbidden, "only the room owner can approve")
	}
	if !s.requests[roomID][requesterID] {
		return model.Room{}, errf(ErrConflict, "there is no pending request from this user")
	}
	u, ok := s.users[requesterID]
	if !ok {
		return model.Room{}, errf(ErrNotFound, "user not found")
	}
	if !slices.Contains(r.ApprovedUserIDs, requesterID) {
		r.ApprovedUserIDs = append(r.ApprovedUserIDs, requesterID)
	}
	s.joinLocked(&o, u, r)
	return r.Clone(), nil
}

// RejectJoin drops a pending join request.
func (s *Service) RejectJoin(ownerID, requesterID, roomID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[roomID]
	if !ok {
		return errf(ErrNotFound, "room not found")
	}
	if r.OwnerID != ownerID {
		return errf(ErrForbidden, "only the room owner can reject")
	}
	delete(s.requests[roomID], requesterID)
	return nil
}

// --- invites -------------------------------------------------------------

// Invite asks inviteeID to join the inviter. If the inviter is in a room the
// invite is for that room; otherwise accepting creates a new room for both.
func (s *Service) Invite(inviterID, inviteeID, message string) (model.Invite, error) {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	inviter, ok := s.users[inviterID]
	if !ok {
		return model.Invite{}, errf(ErrNotFound, "user not found")
	}
	invitee, ok := s.users[inviteeID]
	if !ok {
		return model.Invite{}, errf(ErrNotFound, "invited user not found")
	}
	if inviterID == inviteeID {
		return model.Invite{}, errf(ErrInvalid, "you cannot invite yourself")
	}
	if invitee.RoomID != nil {
		return model.Invite{}, errf(ErrConflict, "%s is already in a room", invitee.Name)
	}
	if !invitee.IsOnline {
		return model.Invite{}, errf(ErrConflict, "%s is offline", invitee.Name)
	}

	msg := model.CleanShortText(message)
	if msg == "" {
		msg = fmt.Sprintf("Hi, it's me, %s.", inviter.Name)
	}
	inv := &model.Invite{
		ID:        s.nextID("invite"),
		InviterID: inviter.ID,
		Inviter:   inviter.Name,
		InviteeID: invitee.ID,
		Message:   msg,
		ExpiresAt: s.now().Add(InviteTTL).Unix(),
	}
	if inviter.RoomID != nil {
		if r, ok := s.rooms[*inviter.RoomID]; ok {
			inv.RoomID, inv.RoomName = r.ID, r.Name
		}
	}
	s.invites[inv.ID] = inv
	o.send([]string{invitee.ID}, model.EventUserInvited, *inv)
	return *inv, nil
}

// AcceptInvite puts the invitee (and, for a new room, the inviter) in a room.
func (s *Service) AcceptInvite(inviteID, inviteeID string) (model.Room, error) {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	inv, err := s.takeInviteLocked(inviteID, inviteeID)
	if err != nil {
		return model.Room{}, err
	}
	inviter, ok1 := s.users[inv.InviterID]
	invitee, ok2 := s.users[inv.InviteeID]
	if !ok1 || !ok2 {
		return model.Room{}, errf(ErrNotFound, "user not found")
	}

	var r *model.Room
	if inv.RoomID != "" {
		r, ok1 = s.rooms[inv.RoomID]
		if !ok1 {
			return model.Room{}, errf(ErrNotFound, "the room no longer exists")
		}
		if inviter.RoomID == nil || *inviter.RoomID != r.ID {
			return model.Room{}, errf(ErrConflict, "%s has left the room", inviter.Name)
		}
	} else {
		if inviter.RoomID != nil {
			return model.Room{}, errf(ErrConflict, "%s has joined another room", inviter.Name)
		}
		r = s.newRoomLocked(inviter, "")
		o.all(model.EventRoomCreated, r.Clone())
		s.joinLocked(&o, inviter, r)
	}
	if !slices.Contains(r.ApprovedUserIDs, invitee.ID) {
		r.ApprovedUserIDs = append(r.ApprovedUserIDs, invitee.ID)
	}
	s.joinLocked(&o, invitee, r)
	return r.Clone(), nil
}

// DeclineInvite drops an invitation and tells the inviter.
func (s *Service) DeclineInvite(inviteID, inviteeID string) error {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()
	inv, err := s.takeInviteLocked(inviteID, inviteeID)
	if err != nil {
		return err
	}
	o.send([]string{inv.InviterID}, model.EventInviteDeclined, *inv)
	return nil
}

func (s *Service) takeInviteLocked(inviteID, inviteeID string) (*model.Invite, error) {
	inv, ok := s.invites[inviteID]
	if !ok {
		return nil, errf(ErrNotFound, "invite not found")
	}
	if inv.InviteeID != inviteeID {
		return nil, errf(ErrForbidden, "this invite is for someone else")
	}
	delete(s.invites, inviteID)
	if s.now().Unix() > inv.ExpiresAt {
		return nil, errf(ErrConflict, "the invite expired")
	}
	return inv, nil
}

// --- timeline ------------------------------------------------------------

// Post adds a chat message or shared item to a room. The body is validated
// with Normalize first, so whatever a client sends is cleaned here. Other
// members get an entry_added event; the poster gets the entry as the return
// value. A Files body starts pending until AttachContent.
func (s *Service) Post(userID, roomID string, body model.Body) (model.Entry, error) {
	if body == nil {
		return model.Entry{}, errf(ErrInvalid, "nothing to post")
	}
	if err := body.Normalize(); err != nil {
		return model.Entry{}, errf(ErrInvalid, "%s", strings.TrimPrefix(err.Error(), model.ErrInvalidBody.Error()+": "))
	}
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	u, r, err := s.memberLocked(userID, roomID)
	if err != nil {
		return model.Entry{}, err
	}
	e, trimmed := s.history.Add(r.ID, u.ID, u.Name, body)
	for _, old := range trimmed {
		s.releaseLocked(old.ID)
	}
	o.send(without(r.UserIDs, u.ID), model.EventEntryAdded, e)
	return e, nil
}

// Timeline returns a room's entries after afterHash (all when empty).
func (s *Service) Timeline(userID, roomID, afterHash string) ([]model.Entry, error) {
	s.mu.Lock()
	_, r, err := s.memberLocked(userID, roomID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.history.After(r.ID, afterHash), nil
}

func (s *Service) memberLocked(userID, roomID string) (*model.User, *model.Room, error) {
	u, ok := s.users[userID]
	if !ok {
		return nil, nil, errf(ErrNotFound, "user not found")
	}
	r, ok := s.rooms[roomID]
	if !ok {
		return nil, nil, errf(ErrNotFound, "room not found")
	}
	if !slices.Contains(r.UserIDs, userID) {
		return nil, nil, errf(ErrForbidden, "you are not in this room")
	}
	return u, r, nil
}

// Retract lets the user who shared an item take it back: its content is
// deleted from the host and everyone in the room sees it as removed. Chat
// messages cannot be retracted.
func (s *Service) Retract(userID, entryID string) (model.Entry, error) {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.history.Find(entryID)
	if !ok {
		return model.Entry{}, errf(ErrNotFound, "shared item not found")
	}
	if e.UserID != userID {
		return model.Entry{}, errf(ErrForbidden, "only the person who shared this item can remove it")
	}
	switch e.Kind() {
	case model.KindChat:
		return model.Entry{}, errf(ErrInvalid, "chat messages cannot be removed")
	case model.KindRemoved:
		return e, nil
	}
	s.releaseLocked(entryID)
	updated, err := s.history.Replace(entryID, &model.Removed{Was: e.Kind()})
	if err != nil {
		return model.Entry{}, errf(ErrNotFound, "shared item not found")
	}
	if r, ok := s.rooms[e.RoomID]; ok {
		o.send(r.UserIDs, model.EventEntryUpdated, updated)
	}
	return updated, nil
}

// --- file content --------------------------------------------------------

// AttachContent records the stored stream behind a Files entry and marks it
// ready. Only the user who posted the entry may attach its content.
func (s *Service) AttachContent(userID, entryID string, c Content) (model.Entry, error) {
	return s.finishFiles(userID, entryID, &c, func(f *model.Files) {
		f.Status, f.Error = model.FileReady, ""
		f.Encoding, f.StoredSize = c.Encoding, c.Size
	})
}

// CheckUploader reports whether userID may upload content for entryID: the
// entry must be their own Files share. The HTTP layer calls it before
// accepting any bytes.
func (s *Service) CheckUploader(userID, entryID string) error {
	e, ok := s.history.Find(entryID)
	if !ok {
		return errf(ErrNotFound, "shared item not found")
	}
	if e.UserID != userID {
		return errf(ErrForbidden, "only the person who shared this item can upload it")
	}
	if _, ok := e.Body.(*model.Files); !ok {
		return errf(ErrInvalid, "only file shares have content")
	}
	return nil
}

// FailContent marks a Files entry as failed, e.g. when the sharer could not
// read or upload the files.
func (s *Service) FailContent(userID, entryID, reason string) (model.Entry, error) {
	reason = model.CleanShortText(reason)
	if reason == "" {
		reason = "sharing failed"
	}
	return s.finishFiles(userID, entryID, nil, func(f *model.Files) {
		f.Status, f.Error = model.FileFailed, reason
	})
}

func (s *Service) finishFiles(userID, entryID string, c *Content, edit func(*model.Files)) (model.Entry, error) {
	var o outbox
	defer s.flush(&o)
	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.history.Find(entryID)
	if !ok {
		return model.Entry{}, errf(ErrNotFound, "shared item not found")
	}
	if e.UserID != userID {
		return model.Entry{}, errf(ErrForbidden, "only the person who shared this item can update it")
	}
	if _, ok := e.Body.(*model.Files); !ok {
		return model.Entry{}, errf(ErrInvalid, "only file shares have content")
	}
	if c != nil {
		s.releaseLocked(entryID)
		s.content[entryID] = *c
	}
	updated, err := s.history.Update(entryID, func(b model.Body) error {
		edit(b.(*model.Files))
		return nil
	})
	if err != nil {
		return model.Entry{}, errf(ErrNotFound, "shared item not found")
	}
	if r, ok := s.rooms[e.RoomID]; ok {
		o.send(r.UserIDs, model.EventEntryUpdated, updated)
	}
	return updated, nil
}

// ContentFor returns the stored stream behind a Files entry, with the entry
// itself, if userID is in the entry's room.
func (s *Service) ContentFor(userID, entryID string) (Content, model.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.history.Find(entryID)
	if !ok {
		return Content{}, model.Entry{}, errf(ErrNotFound, "shared item not found")
	}
	if _, _, err := s.memberLocked(userID, e.RoomID); err != nil {
		return Content{}, model.Entry{}, err
	}
	c, ok := s.content[entryID]
	if !ok {
		// The entry comes back too, so the caller can see whether it is
		// still uploading and stream it live.
		return Content{}, e, errf(ErrConflict, "the files are not ready yet")
	}
	return c, e, nil
}

func (s *Service) releaseLocked(entryID string) {
	if c, ok := s.content[entryID]; ok {
		_ = s.remove(c.Path)
		delete(s.content, entryID)
	}
}

// --- housekeeping --------------------------------------------------------

// Cleanup drops expired invites. The host calls it periodically.
func (s *Service) Cleanup() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().Unix()
	for id, inv := range s.invites {
		if now > inv.ExpiresAt {
			delete(s.invites, id)
		}
	}
}

// StoredFiles returns the paths of all stored clip content, for shutdown
// cleanup.
func (s *Service) StoredFiles() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.content))
	for _, c := range s.content {
		out = append(out, c.Path)
	}
	return out
}

func without(ids []string, drop string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == drop })
}
