package app

// The clipboard gopher.
//
// Copy anything in another app and the gopher pops up next to the pointer,
// grabs the item and shares it with your room, so the people you work with
// can paste it on their machines. It shows every time, so a share never
// happens without you seeing it, and it offers Undo for a few seconds.
// Items that password managers mark as private are never shared; the
// gopher covers its eyes instead.
//
// Press Control+Shift+V anywhere and the gopher brings the room's five most
// recent items. Pick one and it lands on your clipboard (files are
// downloaded first), then the app steps aside so the next paste goes where
// you were working.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/client"
	"github.com/Rc121122/GoTeamWork/internal/clipboard"
	"github.com/Rc121122/GoTeamWork/internal/model"
)

// Copy modes, set from Settings.
const (
	CopyAuto = "auto" // share at once; the gopher shows it with Undo
	CopyAsk  = "ask"  // the gopher offers to share; nothing goes without a click
	CopyOff  = "off"  // ignore copies
)

// clipWatch reacts to the user copying something elsewhere.
type clipWatch struct {
	mu      sync.Mutex
	mode    string
	focused bool // our own window has focus: copies inside the app are not shares
	pending *clipboard.ClipboardItem
	at      time.Time
	// wrote is a fingerprint of what the app itself last put on the
	// clipboard, so pasting a team item does not share it straight back.
	wrote   [32]byte
	wroteAt time.Time
}

func newClipWatch() *clipWatch { return &clipWatch{mode: CopyAuto} }

func startClipWatch(ctx context.Context, a *App) *clipWatch {
	w := newClipWatch()
	if err := clipboard.Init(); err != nil {
		a.opts.Log.Warn("clipboard unavailable; the clipboard gopher is off", "err", err)
		return w
	}
	changes := clipboard.Watch(ctx.Done())
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-changes:
				// Give the source app a moment to finish writing all formats.
				time.Sleep(60 * time.Millisecond)
				a.onCopy()
			}
		}
	}()
	return w
}

func fingerprint(item *clipboard.ClipboardItem) [32]byte {
	h := sha256.New()
	h.Write([]byte(item.Type))
	h.Write([]byte{0})
	h.Write([]byte(item.Text))
	h.Write([]byte{0})
	h.Write(item.Image)
	h.Write([]byte{0})
	h.Write([]byte(strings.Join(item.Files, "\x00")))
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// noteWrite records what the app put on the clipboard.
func (w *clipWatch) noteWrite(item *clipboard.ClipboardItem) {
	w.mu.Lock()
	w.wrote, w.wroteAt = fingerprint(item), time.Now()
	w.mu.Unlock()
}

// isOurs reports whether item is what the app itself last wrote.
func (w *clipWatch) isOurs(item *clipboard.ClipboardItem) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.wroteAt.IsZero() && w.wrote == fingerprint(item) && time.Since(w.wroteAt) < 10*time.Minute
}

// onCopy runs after every clipboard change.
func (a *App) onCopy() {
	w := a.clip
	w.mu.Lock()
	mode, focused := w.mode, w.focused
	w.mu.Unlock()
	if mode == CopyOff || focused || a.ov.picking() {
		return
	}
	s, err := a.session()
	if err != nil {
		return // nothing to share into
	}
	private, known := clipboard.Concealed()
	if private {
		a.showOverlay(OverlayState{Mode: OverlayPrivate}, false)
		return
	}
	item, err := clipboard.ReadClipboard()
	if err != nil || w.isOurs(item) {
		return
	}
	ctx, cancel := a.callCtx()
	room, err := currentRoom(ctx, s.c)
	cancel()
	if err != nil {
		return // not in a room: stay quiet
	}

	st := OverlayState{Kind: string(item.Type), Preview: previewOf(item), Image: thumbnail(item.Image), Room: room.Name}
	// Without a way to see private markers (some Linux sessions), never
	// share on our own: ask instead.
	if mode == CopyAsk || !known {
		w.mu.Lock()
		w.pending, w.at = item, time.Now()
		w.mu.Unlock()
		st.Mode = OverlayOffer
		a.showOverlay(st, false)
		return
	}
	e, err := a.shareItem(item)
	if err != nil {
		a.emit(EventNotice, Notice{Level: "error", Message: "Could not share what you copied: " + err.Error()})
		return
	}
	st.Mode, st.EntryID = OverlayShared, e.ID
	a.showOverlay(st, false)
}

func (a *App) shareItem(item *clipboard.ClipboardItem) (model.Entry, error) {
	switch item.Type {
	case clipboard.ClipboardText:
		return a.post(&model.Text{Text: item.Text})
	case clipboard.ClipboardImage:
		return a.post(&model.Image{PNG: item.Image})
	case clipboard.ClipboardFile:
		return a.ShareFiles(item.Files)
	default:
		return model.Entry{}, errors.New("the clipboard is empty")
	}
}

func currentRoom(ctx context.Context, c *client.Client) (model.Room, error) {
	me, err := c.Me(ctx)
	if err != nil {
		return model.Room{}, err
	}
	if me.RoomID == nil {
		return model.Room{}, errNoRoom
	}
	rooms, err := c.Rooms(ctx)
	if err != nil {
		return model.Room{}, err
	}
	for _, r := range rooms {
		if r.ID == *me.RoomID {
			return r, nil
		}
	}
	return model.Room{}, errNoRoom
}

func previewOf(item *clipboard.ClipboardItem) string {
	switch item.Type {
	case clipboard.ClipboardText:
		return (&model.Text{Text: item.Text}).Preview()
	case clipboard.ClipboardImage:
		return "Image"
	default:
		if len(item.Files) == 1 {
			return filepath.Base(item.Files[0])
		}
		return fmt.Sprintf("%d items", len(item.Files))
	}
}

// thumbnail returns a data URL for small PNGs, so the gopher can hold the
// picture itself. Large images show as an icon instead.
func thumbnail(png []byte) string {
	if len(png) == 0 || len(png) > 600<<10 {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

// SetCopyMode chooses what happens when you copy in another app: "auto",
// "ask" or "off".
func (a *App) SetCopyMode(mode string) error {
	switch mode {
	case CopyAuto, CopyAsk, CopyOff:
	default:
		return fmt.Errorf("unknown copy mode %q", mode)
	}
	if a.clip == nil {
		return nil
	}
	a.clip.mu.Lock()
	a.clip.mode = mode
	a.clip.mu.Unlock()
	return nil
}

// SetWindowFocused tells the app whether its window has focus. Copies made
// inside the app (a join code, say) are not shared.
func (a *App) SetWindowFocused(focused bool) {
	if a.clip == nil || a.ov.active() {
		return
	}
	a.clip.mu.Lock()
	a.clip.focused = focused
	a.clip.mu.Unlock()
}

// ShareClipboard shares what the gopher offered (or, if that expired,
// whatever is on the clipboard now) in the current room.
func (a *App) ShareClipboard() (model.Entry, error) {
	var item *clipboard.ClipboardItem
	if a.clip != nil {
		a.clip.mu.Lock()
		if a.clip.pending != nil && time.Since(a.clip.at) < clipboard.ClipboardCacheTTL {
			item = a.clip.pending
		}
		a.clip.pending = nil
		a.clip.mu.Unlock()
	}
	if item == nil {
		if private, _ := clipboard.Concealed(); private {
			return model.Entry{}, errors.New("the clipboard holds something marked private, so it was not shared")
		}
		var err error
		if item, err = clipboard.ReadClipboard(); err != nil {
			return model.Entry{}, errors.New("could not read the clipboard")
		}
	}
	return a.shareItem(item)
}

// RetractEntry takes back an item you shared: everyone sees it as removed
// and the host deletes its content.
func (a *App) RetractEntry(entryID string) error {
	a.xfers.cancel("up:" + entryID)
	_, err := with(a, func(ctx context.Context, c *client.Client) (model.Entry, error) {
		return c.Retract(ctx, entryID)
	})
	return err
}

// --- paste --------------------------------------------------------------------

// RecentItem is one choice in the paste picker.
type RecentItem struct {
	EntryID  string `json:"entryId"`
	Kind     string `json:"kind"`
	Preview  string `json:"preview"`
	UserName string `json:"userName"`
	Mine     bool   `json:"mine"`
	Time     int64  `json:"time"`
	Size     int64  `json:"size,omitempty"`  // files: total size
	Image    string `json:"image,omitempty"` // small images: data URL
}

// PickerSize is how many items the paste picker shows.
const PickerSize = 5

// recent picks the newest pasteable items from a timeline, newest first.
func recent(entries []model.Entry, me string) []RecentItem {
	var out []RecentItem
	for i := len(entries) - 1; i >= 0 && len(out) < PickerSize; i-- {
		e := entries[i]
		it := RecentItem{EntryID: e.ID, Kind: string(e.Kind()), Preview: e.Body.Preview(), UserName: e.UserName, Mine: e.UserID == me, Time: e.Time}
		switch b := e.Body.(type) {
		case *model.Text:
		case *model.Image:
			it.Image = thumbnail(b.PNG)
		case *model.Files:
			if b.Status == model.FileFailed {
				continue
			}
			it.Size = b.TotalSize
		default:
			continue // chat messages and removed items
		}
		out = append(out, it)
	}
	return out
}

func (a *App) roomTimeline() (*session, []model.Entry, error) {
	s, err := a.session()
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := a.callCtx()
	defer cancel()
	room, err := currentRoom(ctx, s.c)
	if err != nil {
		return s, nil, err
	}
	entries, err := s.c.Timeline(ctx, room.ID, "")
	if err != nil {
		return s, nil, friendly(err, s.where())
	}
	return s, entries, nil
}

// RecentItems returns the newest shared items in the current room, newest
// first.
func (a *App) RecentItems() ([]RecentItem, error) {
	s, entries, err := a.roomTimeline()
	if err != nil {
		return nil, err
	}
	return recent(entries, s.user.ID), nil
}

// PasteResult says what PasteItem put on the clipboard.
type PasteResult struct {
	Kind string `json:"kind"`
	// Note is set when files could not go on the clipboard itself (some
	// Linux desktops): their paths are copied as text and the folder opens.
	Note string `json:"note,omitempty"`
}

// PasteItem puts a shared item on your clipboard, ready to paste. Files are
// downloaded first (progress arrives as gtw:transfer events) unless they
// already were.
func (a *App) PasteItem(entryID string) (PasteResult, error) {
	_, entries, err := a.roomTimeline()
	if err != nil {
		return PasteResult{}, err
	}
	var entry *model.Entry
	for i := range entries {
		if entries[i].ID == entryID {
			entry = &entries[i]
		}
	}
	if entry == nil {
		return PasteResult{}, errors.New("that item is no longer in the room")
	}
	res := PasteResult{Kind: string(entry.Kind())}
	switch b := entry.Body.(type) {
	case *model.Text:
		return res, a.writeClipboard(&clipboard.ClipboardItem{Type: clipboard.ClipboardText, Text: b.Text})
	case *model.Image:
		return res, a.writeClipboard(&clipboard.ClipboardItem{Type: clipboard.ClipboardImage, Image: b.PNG})
	case *model.Files:
		paths := a.savedPaths(entryID)
		if paths == nil {
			if paths, err = a.Download(entryID); err != nil {
				return res, err
			}
		}
		err := a.writeClipboard(&clipboard.ClipboardItem{Type: clipboard.ClipboardFile, Files: paths})
		if errors.Is(err, clipboard.ErrNoFileCopy) {
			text := strings.Join(paths, "\n")
			if err := a.writeClipboard(&clipboard.ClipboardItem{Type: clipboard.ClipboardText, Text: text}); err != nil {
				return res, err
			}
			_ = a.RevealPath(paths[0])
			res.Note = "Files can't go on the clipboard here, so their locations were copied and the folder is open."
			return res, nil
		}
		return res, err
	default:
		return res, errors.New("this item cannot be pasted")
	}
}

// writeClipboard puts item on the clipboard and remembers it, so the copy
// watcher does not share it straight back.
func (a *App) writeClipboard(item *clipboard.ClipboardItem) error {
	if a.clip != nil {
		a.clip.noteWrite(item)
	}
	switch item.Type {
	case clipboard.ClipboardText:
		return clipboard.WriteText(item.Text)
	case clipboard.ClipboardImage:
		return clipboard.WriteImage(item.Image)
	default:
		return clipboard.WriteFiles(item.Files)
	}
}

// savedPaths returns where a files entry was already downloaded, if all of
// it is still there.
func (a *App) savedPaths(entryID string) []string {
	a.mu.Lock()
	paths := a.saved[entryID]
	a.mu.Unlock()
	if len(paths) == 0 {
		return nil
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			return nil
		}
	}
	return paths
}

// CopyEntry puts a shared text or image back on your own clipboard.
func (a *App) CopyEntry(roomID, entryID string) error {
	entries, err := with(a, func(ctx context.Context, c *client.Client) ([]model.Entry, error) {
		return c.Timeline(ctx, roomID, "")
	})
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.ID != entryID {
			continue
		}
		switch b := e.Body.(type) {
		case *model.Text:
			return a.writeClipboard(&clipboard.ClipboardItem{Type: clipboard.ClipboardText, Text: b.Text})
		case *model.Chat:
			return a.writeClipboard(&clipboard.ClipboardItem{Type: clipboard.ClipboardText, Text: b.Text})
		case *model.Image:
			return a.writeClipboard(&clipboard.ClipboardItem{Type: clipboard.ClipboardImage, Image: b.PNG})
		default:
			return errors.New("files are downloaded, not copied")
		}
	}
	return errors.New("that item is no longer in the room")
}
