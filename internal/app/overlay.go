package app

import (
	"errors"
	"runtime"
	"sync"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/cursor"
	"github.com/Rc121122/GoTeamWork/internal/hotkey"
	"github.com/Rc121122/GoTeamWork/internal/overlay"
)

// Overlay modes, sent to the frontend as OverlayState.Mode.
const (
	OverlayNone    = "none"
	OverlayShared  = "shared"  // the gopher grabbed what you copied and shared it
	OverlayPrivate = "private" // the item was marked private and was not shared
	OverlayOffer   = "offer"   // ask mode: click the gopher to share
	OverlayPicker  = "picker"  // Control+Shift+V: choose a team item to paste
)

// OverlayState is sent as gtw:overlay whenever the gopher appears or goes.
type OverlayState struct {
	Mode    string `json:"mode"`
	Kind    string `json:"kind,omitempty"` // what was copied: text, image or file
	Preview string `json:"preview,omitempty"`
	Image   string `json:"image,omitempty"` // small images: data URL
	Room    string `json:"room,omitempty"`
	EntryID string `json:"entryId,omitempty"` // the new entry, for Undo

	Items []RecentItem `json:"items,omitempty"`
	// Reason explains an empty picker: "no-session", "no-room", "empty" or
	// "error".
	Reason   string `json:"reason,omitempty"`
	Shortcut string `json:"shortcut"`
}

// overlaySize is the window size for each mode, in logical pixels. The
// gopher's animations are drawn to fit these.
func overlaySize(mode string) (int, int) {
	switch mode {
	case OverlayPicker:
		return 420, 460
	case OverlayPrivate:
		return 260, 210
	default:
		return 300, 250
	}
}

// overlayCtl tracks the overlay. seq serialises showing and hiding, which
// move the real window; mu guards the state that other code reads.
type overlayCtl struct {
	seq    sync.Mutex
	mu     sync.Mutex
	mode   string
	token  int
	native bool
}

func (o *overlayCtl) current() string {
	if o == nil {
		return OverlayNone
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.mode == "" {
		return OverlayNone
	}
	return o.mode
}

func (o *overlayCtl) active() bool  { return o.current() != OverlayNone }
func (o *overlayCtl) picking() bool { return o.current() == OverlayPicker }

// showOverlay turns the window into the gopher overlay. A copy never
// interrupts the picker, and a copy overlay never takes focus.
func (a *App) showOverlay(st OverlayState, focus bool) {
	if a.rt == nil || a.ov == nil {
		return
	}
	o := a.ov
	o.seq.Lock()
	defer o.seq.Unlock()

	o.mu.Lock()
	if o.mode == OverlayPicker && st.Mode != OverlayPicker {
		o.mu.Unlock()
		return
	}
	wasActive := o.mode != "" && o.mode != OverlayNone
	o.mode = st.Mode
	o.token++
	token := o.token
	o.mu.Unlock()

	st.Shortcut = a.ShortcutInfo().Label
	a.emit(EventOverlay, st) // render the gopher before the window shrinks
	if !wasActive {
		time.Sleep(50 * time.Millisecond)
		a.rt.SetMinSize(0, 0)
	}
	w, h := overlaySize(st.Mode)
	native := overlay.Enter(overlay.Request{Width: w, Height: h, Focus: focus})
	if !native {
		x, y, ok := cursor.Position()
		a.rt.PlaceWindow(true, w, h, x-w/2, y-h-14, ok)
	}
	o.mu.Lock()
	o.native = native
	o.mu.Unlock()

	// The frontend closes the overlay when its animation ends; this is a
	// backstop in case it never does.
	limit := 10 * time.Second
	if st.Mode == OverlayPicker {
		limit = 2 * time.Minute
	}
	time.AfterFunc(limit, func() { a.closeOverlay(token) })
}

// closeOverlay restores the window. token 0 closes whatever is shown;
// otherwise only that showing.
func (a *App) closeOverlay(token int) {
	if a.rt == nil || a.ov == nil {
		return
	}
	o := a.ov
	o.seq.Lock()
	defer o.seq.Unlock()
	o.mu.Lock()
	if o.mode == "" || o.mode == OverlayNone || (token != 0 && token != o.token) {
		o.mu.Unlock()
		return
	}
	o.mode = OverlayNone
	native := o.native
	o.mu.Unlock()

	if native {
		overlay.Exit()
	} else {
		a.rt.PlaceWindow(false, 0, 0, 0, 0, false)
	}
	a.rt.SetMinSize(a.opts.MinWidth, a.opts.MinHeight)
	a.emit(EventOverlay, OverlayState{Mode: OverlayNone})
}

// CloseOverlay hides the gopher and gives focus back to the app you were in.
func (a *App) CloseOverlay() { a.closeOverlay(0) }

// OpenMainWindow hides the gopher and shows the main window.
func (a *App) OpenMainWindow() {
	a.closeOverlay(0)
	if a.rt != nil {
		a.rt.ShowWindow()
	}
}

// ShowPicker opens the paste picker, as Control+Shift+V does.
func (a *App) ShowPicker() { a.togglePicker(false) }

func (a *App) togglePicker(toggle bool) {
	if toggle && a.ov.picking() {
		a.closeOverlay(0)
		return
	}
	st := OverlayState{Mode: OverlayPicker}
	s, entries, err := a.roomTimeline()
	switch {
	case errors.Is(err, errNotConnected):
		st.Reason = "no-session"
	case errors.Is(err, errNoRoom):
		st.Reason = "no-room"
	case err != nil:
		st.Reason = "error"
	default:
		if st.Items = recent(entries, s.user.ID); len(st.Items) == 0 {
			st.Reason = "empty"
		}
	}
	a.showOverlay(st, true)
}

// ShortcutInfo describes the global paste shortcut.
type ShortcutInfo struct {
	Label     string `json:"label"`
	Available bool   `json:"available"`
	Problem   string `json:"problem,omitempty"`
}

// ShortcutInfo reports whether Control+Shift+V works system-wide.
func (a *App) ShortcutInfo() ShortcutInfo {
	label := "Ctrl+Shift+V"
	if runtime.GOOS == "darwin" {
		label = "⌃⇧V"
	}
	a.mu.Lock()
	err, registered := a.hotkeyErr, a.hotkeyOn
	a.mu.Unlock()
	info := ShortcutInfo{Label: label, Available: registered}
	switch {
	case errors.Is(err, hotkey.ErrTaken):
		info.Problem = "Another app already uses " + label + "."
	case errors.Is(err, hotkey.ErrUnsupported):
		info.Problem = "This desktop does not allow global shortcuts (Wayland). Open the picker from the room instead."
	case err != nil:
		info.Problem = err.Error()
	}
	return info
}

func (a *App) startHotkey() {
	hk, err := hotkey.Register('V')
	a.mu.Lock()
	a.hotkeyErr, a.hotkeyOn = err, err == nil
	a.mu.Unlock()
	if err != nil {
		a.opts.Log.Info("global paste shortcut unavailable", "err", err)
		return
	}
	go func() {
		for range hk.Pressed {
			a.togglePicker(true)
		}
	}()
	go func() {
		<-a.ctx.Done()
		hk.Unregister()
	}()
}
