package model

import (
	"encoding/json"
	"fmt"
)

// Entry is one item in a room's timeline: a chat message or a shared
// clipboard item. Entries are chained by hash (see the history package).
type Entry struct {
	ID         string `json:"id"`
	RoomID     string `json:"roomId"`
	UserID     string `json:"userId"`
	UserName   string `json:"userName"`
	Time       int64  `json:"time"` // unix seconds
	ParentHash string `json:"parentHash,omitempty"`
	Hash       string `json:"hash"`
	Body       Body   `json:"-"`
}

// Kind returns the body's kind, or "" if the entry has no body.
func (e Entry) Kind() Kind {
	if e.Body == nil {
		return ""
	}
	return e.Body.Kind()
}

// Clone returns a deep copy of e.
func (e Entry) Clone() Entry {
	if e.Body != nil {
		e.Body = e.Body.clone()
	}
	return e
}

// entryJSON is the wire shape: the entry fields plus "kind" and "body".
type entryJSON struct {
	entryFields
	Kind Kind            `json:"kind"`
	Body json.RawMessage `json:"body"`
}

// entryFields is Entry without its methods, to avoid recursion when
// marshalling.
type entryFields Entry

// MarshalJSON writes the body together with its kind.
func (e Entry) MarshalJSON() ([]byte, error) {
	body, err := json.Marshal(e.Body)
	if err != nil {
		return nil, err
	}
	return json.Marshal(entryJSON{entryFields: entryFields(e), Kind: e.Kind(), Body: body})
}

// UnmarshalJSON picks the concrete Body type from "kind".
func (e *Entry) UnmarshalJSON(b []byte) error {
	var raw entryJSON
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	body, ok := NewBody(raw.Kind)
	if !ok {
		return fmt.Errorf("unknown entry kind %q", raw.Kind)
	}
	if len(raw.Body) > 0 && string(raw.Body) != "null" {
		if err := json.Unmarshal(raw.Body, body); err != nil {
			return fmt.Errorf("%s body: %w", raw.Kind, err)
		}
	}
	*e = Entry(raw.entryFields)
	e.Body = body
	return nil
}

// DecodeBody decodes a {"kind": ..., "body": ...} request into a Body.
func DecodeBody(kind Kind, raw json.RawMessage) (Body, error) {
	body, ok := NewBody(kind)
	if !ok {
		return nil, invalid("unknown kind %q", kind)
	}
	if err := json.Unmarshal(raw, body); err != nil {
		return nil, invalid("malformed %s body", kind)
	}
	return body, nil
}
