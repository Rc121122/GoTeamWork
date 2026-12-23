// Package history keeps each room's timeline of chat messages and shared
// items.
//
// Every entry carries the hash of its parent, like a tiny git log, so a
// client that reconnects can ask for "everything after hash X" and get only
// what it missed. If X was trimmed away, the client gets the whole window and
// resynchronises.
package history

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/model"
)

// DefaultMaxEntries bounds memory per room on a long-running host.
const DefaultMaxEntries = 1000

// Pool stores timelines per room. It is safe for concurrent use and never
// hands out pointers into its storage: callers always get copies.
type Pool struct {
	mu      sync.RWMutex
	rooms   map[string][]*model.Entry
	byID    map[string]*model.Entry
	counter int

	MaxEntries int
	now        func() time.Time
}

// New returns an empty pool.
func New() *Pool {
	return &Pool{
		rooms:      map[string][]*model.Entry{},
		byID:       map[string]*model.Entry{},
		MaxEntries: DefaultMaxEntries,
		now:        time.Now,
	}
}

// Add appends body to a room's timeline and returns a copy of the entry. It
// returns the entries trimmed to stay within MaxEntries so the caller can
// release anything they referenced (such as stored files).
func (p *Pool) Add(roomID, userID, userName string, body model.Body) (added model.Entry, trimmed []model.Entry) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.counter++
	e := &model.Entry{
		ID:       fmt.Sprintf("e_%d", p.counter),
		RoomID:   roomID,
		UserID:   userID,
		UserName: userName,
		Time:     p.now().Unix(),
		Body:     body,
	}
	e.Body = e.Clone().Body
	if list := p.rooms[roomID]; len(list) > 0 {
		e.ParentHash = list[len(list)-1].Hash
	}
	e.Hash = hashEntry(e)

	p.rooms[roomID] = append(p.rooms[roomID], e)
	p.byID[e.ID] = e
	return e.Clone(), p.trim(roomID)
}

func (p *Pool) trim(roomID string) []model.Entry {
	list := p.rooms[roomID]
	if p.MaxEntries <= 0 || len(list) <= p.MaxEntries {
		return nil
	}
	drop := len(list) - p.MaxEntries
	out := make([]model.Entry, 0, drop)
	for _, e := range list[:drop] {
		delete(p.byID, e.ID)
		out = append(out, e.Clone())
	}
	p.rooms[roomID] = append([]*model.Entry(nil), list[drop:]...)
	return out
}

// After returns the entries that follow afterHash. With an empty or unknown
// hash it returns the whole window, so a client can always resync.
func (p *Pool) After(roomID, afterHash string) []model.Entry {
	p.mu.RLock()
	defer p.mu.RUnlock()

	list := p.rooms[roomID]
	start := 0
	if afterHash != "" {
		for i, e := range list {
			if e.Hash == afterHash {
				start = i + 1
				break
			}
		}
	}
	out := make([]model.Entry, 0, len(list)-start)
	for _, e := range list[start:] {
		out = append(out, e.Clone())
	}
	return out
}

// Find returns a copy of the entry with id.
func (p *Pool) Find(id string) (model.Entry, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	e, ok := p.byID[id]
	if !ok {
		return model.Entry{}, false
	}
	return e.Clone(), true
}

// Update edits an entry's body in place under the pool's lock. The hash is
// not recomputed: it identifies the entry as it was posted, while updates
// (such as an upload finishing) are delivered as events.
func (p *Pool) Update(id string, edit func(model.Body) error) (model.Entry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.byID[id]
	if !ok {
		return model.Entry{}, fmt.Errorf("entry %s not found", id)
	}
	if err := edit(e.Body); err != nil {
		return model.Entry{}, err
	}
	return e.Clone(), nil
}

// Replace swaps an entry's body, as when its sharer removes it. Like Update
// it keeps the hash.
func (p *Pool) Replace(id string, body model.Body) (model.Entry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.byID[id]
	if !ok {
		return model.Entry{}, fmt.Errorf("entry %s not found", id)
	}
	e.Body = body
	return e.Clone(), nil
}

// DropRoom forgets a room and returns the entries it held.
func (p *Pool) DropRoom(roomID string) []model.Entry {
	p.mu.Lock()
	defer p.mu.Unlock()
	list := p.rooms[roomID]
	out := make([]model.Entry, 0, len(list))
	for _, e := range list {
		delete(p.byID, e.ID)
		out = append(out, e.Clone())
	}
	delete(p.rooms, roomID)
	return out
}

func hashEntry(e *model.Entry) string {
	payload := struct {
		ID, RoomID, UserID, UserName, ParentHash string
		Time                                     int64
		Kind                                     model.Kind
		Body                                     model.Body
	}{e.ID, e.RoomID, e.UserID, e.UserName, e.ParentHash, e.Time, e.Kind(), e.Body}
	b, _ := json.Marshal(payload) // plain data, cannot fail
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
