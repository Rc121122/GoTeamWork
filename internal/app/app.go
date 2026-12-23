// Package app is the only Go code the frontend talks to. Wails binds the
// exported methods of *App; each one returns plain data or an error with a
// message written for users.
//
// The frontend only renders. Everything else happens here: running the
// host, connecting to one, discovery, TLS, the event stream, clipboard
// capture and file transfers. Events flow to the frontend through Runtime.
//
// Frontend events (see frontend/src/api/events.ts):
//
//	gtw:event       a host event, passed through as {type, data, timestamp}
//	gtw:connection  connection state changes, ConnectionState
//	gtw:transfer    upload and download progress, TransferState
//	gtw:host        the hosted server changed; refetch HostOverview
//	gtw:overlay     the clipboard gopher appears or goes, OverlayState
//	gtw:notice      a message for the user, Notice
package app

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/overlay"
	"github.com/Rc121122/GoTeamWork/internal/remote"
)

// Event names sent to the frontend.
const (
	EventHost       = "gtw:event"
	EventConnection = "gtw:connection"
	EventTransfer   = "gtw:transfer"
	EventHostChange = "gtw:host"
	EventOverlay    = "gtw:overlay"
	EventNotice     = "gtw:notice"
)

// Notice is sent as gtw:notice for things the user should see but that did
// not come from a call they made, such as a failed drop.
type Notice struct {
	Level   string `json:"level"` // "info" or "error"
	Message string `json:"message"`
}

// Runtime is what the app needs from the desktop shell. main.go implements it
// with the Wails runtime; tests use a fake.
type Runtime interface {
	Emit(event string, data any)
	// OpenPath reveals a file or folder in the system file manager.
	OpenPath(path string)
	// PickFiles shows a file picker and returns the chosen paths.
	PickFiles(title string) ([]string, error)
	// SetMinSize sets the window's minimum size; the overlay lifts it.
	SetMinSize(width, height int)
	// PlaceWindow is the portable overlay for platforms the overlay package
	// does not handle natively: on=true saves the window's size and place,
	// then shows it small at x, y (centred when hasXY is false) above other
	// windows; on=false puts it back.
	PlaceWindow(on bool, width, height, x, y int, hasXY bool)
	// ShowWindow brings the main window up.
	ShowWindow()
}

// Options configure the app. Zero values pick sensible defaults.
type Options struct {
	ConfigDir    string // keys and known hosts; default <user config>/GoTeamWork
	DataDir      string // stored shares when hosting; default <user cache>/GoTeamWork
	DownloadsDir string // received files; default ~/Downloads/GoTeamWork
	Port         int    // preferred host port; default DefaultPort
	MinWidth     int    // the main window's minimum size, restored after the overlay
	MinHeight    int
	Version      string
	Log          *slog.Logger

	// RemoteRegion, if set, is the internet relay to use instead of the
	// nearest public one. Tests run their own.
	RemoteRegion *remote.Region
}

// DefaultPort is the port a host listens on when it is free.
const DefaultPort = 47821

// App is bound to the frontend.
type App struct {
	opts Options
	rt   Runtime
	ctx  context.Context
	stop context.CancelFunc

	mu   sync.Mutex
	host *hostNode
	sess *session

	known *knownHosts
	clip  *clipWatch
	ov    *overlayCtl
	xfers *transfers
	saved map[string][]string // entry ID -> where its files were downloaded

	hotkeyErr error
	hotkeyOn  bool
}

// New returns an App. Call Start before use.
func New(opts Options) *App {
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	if opts.Port == 0 {
		opts.Port = DefaultPort
	}
	if opts.MinWidth == 0 {
		opts.MinWidth, opts.MinHeight = 820, 560
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.ConfigDir == "" {
		if d, err := os.UserConfigDir(); err == nil {
			opts.ConfigDir = filepath.Join(d, "GoTeamWork")
		} else {
			opts.ConfigDir = filepath.Join(os.TempDir(), "GoTeamWork-config")
		}
	}
	if opts.DataDir == "" {
		if d, err := os.UserCacheDir(); err == nil {
			opts.DataDir = filepath.Join(d, "GoTeamWork")
		} else {
			opts.DataDir = filepath.Join(os.TempDir(), "GoTeamWork-data")
		}
	}
	if opts.DownloadsDir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			opts.DownloadsDir = filepath.Join(home, "Downloads", "GoTeamWork")
		} else {
			opts.DownloadsDir = filepath.Join(os.TempDir(), "GoTeamWork-downloads")
		}
	}
	a := &App{opts: opts, ov: &overlayCtl{}, saved: map[string][]string{}}
	a.known = loadKnownHosts(filepath.Join(opts.ConfigDir, "known-hosts.json"))
	a.xfers = newTransfers()
	return a
}

// Start wires the app to the shell. It is a function, not a method, so Wails
// does not expose it to the frontend.
func Start(a *App, ctx context.Context, rt Runtime) {
	a.ctx, a.stop = context.WithCancel(ctx)
	a.rt = rt
	a.clip = startClipWatch(a.ctx, a)
	go a.startHotkey()
	overlay.KeepReachable()
}

// Stop shuts everything down: transfers, the session and the host.
func Stop(a *App) {
	if a.stop != nil {
		a.stop()
	}
	a.xfers.cancelAll()
	a.mu.Lock()
	sess, host := a.sess, a.host
	a.sess, a.host = nil, nil
	a.mu.Unlock()
	if sess != nil {
		sess.close()
	}
	if host != nil {
		host.close()
	}
}

func (a *App) emit(event string, data any) {
	if a.rt != nil {
		a.rt.Emit(event, data)
	}
}

func (a *App) callCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.baseCtx(), 15*time.Second)
}

// baseCtx is the app's lifetime context, or Background before Start.
func (a *App) baseCtx() context.Context {
	if a.ctx == nil {
		return context.Background()
	}
	return a.ctx
}

// errNotConnected is returned by calls that need a session.
var errNotConnected = errors.New("you are not connected to a host")

func (a *App) session() (*session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sess == nil {
		return nil, errNotConnected
	}
	return a.sess, nil
}

// Version returns the app version.
func (a *App) Version() string { return a.opts.Version }

// HandleDrop shares files dropped on the window. It is a function rather
// than a method so it is not exposed to the frontend.
func HandleDrop(a *App, paths []string) {
	go func() {
		if _, err := a.ShareFiles(paths); err != nil {
			a.emit(EventNotice, Notice{Level: "error", Message: err.Error()})
		}
	}()
}
