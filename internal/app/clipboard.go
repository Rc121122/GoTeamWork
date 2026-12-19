package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/client"
	"github.com/Rc121122/GoTeamWork/internal/clipboard"
	"github.com/Rc121122/GoTeamWork/internal/cursor"
	"github.com/Rc121122/GoTeamWork/internal/model"
)

// ClipboardHint is sent as gtw:clipboard when the user copies something, so
// the frontend can show the share HUD near the pointer.
type ClipboardHint struct {
	Kind    string `json:"kind"` // "text", "image" or "file"
	Preview string `json:"preview"`
	ScreenX int    `json:"screenX"`
	ScreenY int    `json:"screenY"`
	HasXY   bool   `json:"hasXY"`
}

// clipWatch remembers the last thing the user copied for a short time, so
// "Share" in the HUD shares exactly what triggered it.
type clipWatch struct {
	mu      sync.Mutex
	pending *clipboard.ClipboardItem
	at      time.Time
	enabled bool
}

func startClipWatch(ctx context.Context, a *App) *clipWatch {
	w := &clipWatch{enabled: true}
	if err := clipboard.Init(); err != nil {
		a.opts.Log.Warn("clipboard unavailable; the share HUD is off", "err", err)
		return w
	}
	if !clipboard.HasAccessibilityPermission() {
		clipboard.RequestAccessibilityPermission()
	}
	changes := clipboard.Watch(ctx.Done())
	go func() {
		var lastFiles []string
		poll := time.NewTicker(700 * time.Millisecond)
		defer poll.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-changes:
				w.capture(a, nil)
			case <-poll.C:
				// The library does not report file copies on Windows; poll
				// for a changed file list there.
				if runtime.GOOS != "windows" {
					continue
				}
				item, err := clipboard.ReadClipboard()
				if err != nil || item.Type != clipboard.ClipboardFile || slices.Equal(item.Files, lastFiles) {
					continue
				}
				lastFiles = item.Files
				w.capture(a, item)
			}
		}
	}()
	return w
}

func (w *clipWatch) capture(a *App, item *clipboard.ClipboardItem) {
	w.mu.Lock()
	enabled := w.enabled
	w.mu.Unlock()
	if !enabled {
		return
	}
	if _, err := a.session(); err != nil {
		return // nothing to share into
	}
	if item == nil {
		// Give the source app a moment to finish writing all formats.
		time.Sleep(50 * time.Millisecond)
		var err error
		if item, err = clipboard.ReadClipboard(); err != nil {
			return
		}
	}
	w.mu.Lock()
	w.pending, w.at = item, time.Now()
	w.mu.Unlock()

	x, y, ok := cursor.Position()
	a.emit(EventClipboard, ClipboardHint{Kind: string(item.Type), Preview: previewOf(item), ScreenX: x, ScreenY: y, HasXY: ok})
}

func (w *clipWatch) take() *clipboard.ClipboardItem {
	w.mu.Lock()
	defer w.mu.Unlock()
	item := w.pending
	w.pending = nil
	if item == nil || time.Since(w.at) > clipboard.ClipboardCacheTTL {
		return nil
	}
	return item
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

// SetClipboardHUD turns the copy-to-share popup on or off.
func (a *App) SetClipboardHUD(on bool) {
	if a.clip == nil {
		return
	}
	a.clip.mu.Lock()
	a.clip.enabled = on
	a.clip.mu.Unlock()
}

// ShareClipboard shares what the user just copied (or, if that expired,
// whatever is on the clipboard now) in their current room.
func (a *App) ShareClipboard() (model.Entry, error) {
	var item *clipboard.ClipboardItem
	if a.clip != nil {
		item = a.clip.take()
	}
	if item == nil {
		var err error
		if item, err = clipboard.ReadClipboard(); err != nil {
			return model.Entry{}, errors.New("could not read the clipboard")
		}
	}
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
			return clipboard.WriteText(b.Text)
		case *model.Chat:
			return clipboard.WriteText(b.Text)
		case *model.Image:
			return clipboard.WriteImage(b.PNG)
		default:
			return errors.New("files are downloaded, not copied")
		}
	}
	return errors.New("that item is no longer in the room")
}
