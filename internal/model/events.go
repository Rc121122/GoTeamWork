package model

// EventType names a real-time event pushed from the host to clients.
type EventType string

const (
	// EventConnected is the first event on every stream. Data: ConnectedPayload.
	EventConnected EventType = "connected"

	EventUserCreated EventType = "user_created" // Data: User
	EventUserOnline  EventType = "user_online"  // Data: PresencePayload
	EventUserOffline EventType = "user_offline" // Data: PresencePayload

	EventRoomCreated EventType = "room_created" // Data: Room
	EventRoomUpdated EventType = "room_updated" // Data: Room
	EventRoomDeleted EventType = "room_deleted" // Data: RoomRef

	EventUserInvited    EventType = "user_invited"    // Data: Invite (to invitee)
	EventInviteDeclined EventType = "invite_declined" // Data: Invite (to inviter)
	EventUserJoined     EventType = "user_joined"     // Data: MembershipPayload
	EventUserLeft       EventType = "user_left"       // Data: MembershipPayload
	EventJoinRequest    EventType = "join_request"    // Data: JoinRequestPayload (to owner)

	// EventEntryAdded carries a new chat message or shared item. Data: Entry
	EventEntryAdded EventType = "entry_added"
	// EventEntryUpdated reports a change to an entry, such as a file upload
	// finishing. Data: Entry
	EventEntryUpdated EventType = "entry_updated"
)

// Event is the envelope for every real-time message.
type Event struct {
	Type      EventType `json:"type"`
	Data      any       `json:"data"`
	Timestamp int64     `json:"timestamp"`
}

// ConnectedPayload confirms a stream is live.
type ConnectedPayload struct {
	UserID string     `json:"userId"`
	Server ServerInfo `json:"server"`
}

// PresencePayload reports a user going online or offline.
type PresencePayload struct {
	UserID   string `json:"userId"`
	UserName string `json:"userName"`
}

// RoomRef identifies a room that no longer exists.
type RoomRef struct {
	RoomID   string `json:"roomId"`
	RoomName string `json:"roomName"`
}

// MembershipPayload reports someone joining or leaving a room.
type MembershipPayload struct {
	RoomID   string `json:"roomId"`
	RoomName string `json:"roomName"`
	UserID   string `json:"userId"`
	UserName string `json:"userName"`
	OwnerID  string `json:"ownerId,omitempty"`
}

// JoinRequestPayload asks a room owner to let someone in.
type JoinRequestPayload struct {
	RoomID        string `json:"roomId"`
	RoomName      string `json:"roomName"`
	RequesterID   string `json:"requesterId"`
	RequesterName string `json:"requesterName"`
}
