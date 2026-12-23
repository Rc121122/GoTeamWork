// Package model holds the data types shared by the host server, the Go client
// and the Wails layer. Everything here is plain data plus validation: no
// locks and no I/O.
//
// These types are also the wire format between host and client, so a change
// to a JSON field name is a protocol change (see ProtocolVersion).
package model

import "slices"

// ProtocolVersion is bumped whenever the HTTP or WebSocket protocol changes in
// a way an older peer would not understand. Clients refuse to connect to a host
// that reports a different version instead of failing in confusing ways later.
const ProtocolVersion = 2

// AppName is the value of ServerInfo.App for every GoTeamWork host.
const AppName = "goteamwork"

// User is a person connected to a host.
type User struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	RoomID   *string `json:"roomId,omitempty"`
	IsOnline bool    `json:"isOnline"`
}

// Clone returns a copy that shares no memory with u.
func (u User) Clone() User {
	if u.RoomID != nil {
		id := *u.RoomID
		u.RoomID = &id
	}
	return u
}

// Room is a collaboration space. Members chat and share clipboard items.
type Room struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	OwnerID         string   `json:"ownerId"`
	UserIDs         []string `json:"userIds"`
	ApprovedUserIDs []string `json:"approvedUserIds"`
}

// Clone returns a copy that shares no memory with r and never has nil slices
// (so it encodes as [] rather than null).
func (r Room) Clone() Room {
	r.UserIDs = append([]string{}, r.UserIDs...)
	r.ApprovedUserIDs = append([]string{}, r.ApprovedUserIDs...)
	return r
}

// HasMember reports whether userID is in the room.
func (r Room) HasMember(userID string) bool { return slices.Contains(r.UserIDs, userID) }

// Invite is a pending invitation from one user to another.
type Invite struct {
	ID        string `json:"id"`
	InviterID string `json:"inviterId"`
	Inviter   string `json:"inviter"`
	InviteeID string `json:"inviteeId"`
	Message   string `json:"message"`
	RoomID    string `json:"roomId,omitempty"`
	RoomName  string `json:"roomName,omitempty"`
	ExpiresAt int64  `json:"expiresAt"`
}

// ServerInfo is what GET /api/info returns without authentication. Clients
// and LAN discovery use it to check they found a GoTeamWork host.
type ServerInfo struct {
	App      string `json:"app"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
}

// Session is what a client receives after registering a user name.
type Session struct {
	User  User   `json:"user"`
	Token string `json:"token"`
}
