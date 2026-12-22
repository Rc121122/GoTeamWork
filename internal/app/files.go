package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/client"
	"github.com/Rc121122/GoTeamWork/internal/model"
	"github.com/Rc121122/GoTeamWork/internal/transfer"
)

var errNoRoom = errors.New("join a room before sharing")

// TransferState is sent as gtw:transfer while files move.
type TransferState struct {
	EntryID   string   `json:"entryId"`
	Direction string   `json:"direction"` // "upload" or "download"
	State     string   `json:"state"`     // "running", "done", "failed", "cancelled"
	Done      int64    `json:"done"`
	Total     int64    `json:"total"`
	Paths     []string `json:"paths,omitempty"` // downloaded items, when done
	Error     string   `json:"error,omitempty"`
}

// transfers tracks running uploads and downloads so they can be cancelled.
type transfers struct {
	mu      sync.Mutex
	running map[string]context.CancelFunc
}

func newTransfers() *transfers { return &transfers{running: map[string]context.CancelFunc{}} }

func (t *transfers) start(parent context.Context, key string) (context.Context, func(), error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, busy := t.running[key]; busy {
		return nil, nil, errors.New("that transfer is already running")
	}
	ctx, cancel := context.WithCancel(parent)
	t.running[key] = cancel
	return ctx, func() {
		cancel()
		t.mu.Lock()
		delete(t.running, key)
		t.mu.Unlock()
	}, nil
}

func (t *transfers) cancel(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c, ok := t.running[key]; ok {
		c()
		return true
	}
	return false
}

func (t *transfers) cancelAll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.running {
		c()
	}
}

// progressEmitter throttles progress events to about ten per second.
func (a *App) progressEmitter(base TransferState) transfer.Progress {
	var last time.Time
	return func(done, total int64) {
		if now := time.Now(); now.Sub(last) >= 100*time.Millisecond {
			last = now
			st := base
			st.State, st.Done, st.Total = "running", done, total
			a.emit(EventTransfer, st)
		}
	}
}

// ShareFiles shares files and folders in your current room. The listing
// appears for everyone at once; the content streams to the host in the
// background, and the entry turns ready when it arrives.
func (a *App) ShareFiles(paths []string) (model.Entry, error) {
	if len(paths) == 0 {
		return model.Entry{}, errors.New("choose at least one file or folder")
	}
	entries, total, err := transfer.Scan(paths)
	if err != nil {
		return model.Entry{}, fmt.Errorf("could not read the files: %w", err)
	}
	e, err := a.post(&model.Files{Entries: entries})
	if err != nil {
		return model.Entry{}, err
	}
	s, err := a.session()
	if err != nil {
		return e, err
	}
	go a.upload(s.c, e.ID, append([]string(nil), paths...), total)
	return e, nil
}

// PickAndShareFiles opens a file picker and shares what the user chooses.
func (a *App) PickAndShareFiles() (model.Entry, error) {
	if a.rt == nil {
		return model.Entry{}, errors.New("no file picker available")
	}
	paths, err := a.rt.PickFiles("Share files")
	if err != nil || len(paths) == 0 {
		return model.Entry{}, err
	}
	return a.ShareFiles(paths)
}

func (a *App) upload(c *client.Client, entryID string, paths []string, total int64) {
	base := TransferState{EntryID: entryID, Direction: "upload", Total: total}
	ctx, done, err := a.xfers.start(a.ctx, "up:"+entryID)
	if err != nil {
		return
	}
	defer done()

	enc := transfer.Frames
	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(transfer.Pack(ctx, pw, paths, enc, total, a.progressEmitter(base)))
	}()
	_, err = c.Upload(ctx, entryID, enc, pr)
	pr.CloseWithError(err)

	st := base
	switch {
	case err == nil:
		st.State, st.Done = "done", total
	case ctx.Err() != nil:
		st.State = "cancelled"
		a.markFailed(c, entryID, "the sender cancelled")
	default:
		st.State, st.Error = "failed", err.Error()
		a.markFailed(c, entryID, "upload failed: "+err.Error())
	}
	a.emit(EventTransfer, st)
}

func (a *App) markFailed(c *client.Client, entryID, reason string) {
	ctx, cancel := a.callCtx()
	defer cancel()
	_ = c.MarkFailed(ctx, entryID, reason)
}

// Download saves a shared files entry into the downloads folder and returns
// the saved paths. Progress is reported as gtw:transfer events.
func (a *App) Download(entryID string) ([]string, error) {
	s, err := a.session()
	if err != nil {
		return nil, err
	}
	ctx, done, err := a.xfers.start(a.ctx, "down:"+entryID)
	if err != nil {
		return nil, err
	}
	defer done()

	base := TransferState{EntryID: entryID, Direction: "download"}
	fail := func(err error) ([]string, error) {
		st := base
		st.State, st.Error = "failed", err.Error()
		if ctx.Err() != nil {
			st.State, st.Error = "cancelled", ""
			err = errors.New("download cancelled")
		}
		a.emit(EventTransfer, st)
		return nil, err
	}

	dl, err := s.c.Download(ctx, entryID)
	if err != nil {
		return fail(friendly(err, s.where()))
	}
	defer dl.Close()
	base.Total = dl.RawSize

	// Unpack into a private staging folder first, then move the finished
	// items into place, so a failed download never leaves partial files
	// next to real ones.
	if err := os.MkdirAll(a.opts.DownloadsDir, 0o755); err != nil {
		return fail(err)
	}
	staging, err := os.MkdirTemp(a.opts.DownloadsDir, ".incoming-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(staging)

	top, err := transfer.Unpack(ctx, dl, dl.Encoding, staging, dl.RawSize, a.progressEmitter(base))
	if err != nil {
		return fail(err)
	}
	var saved []string
	for _, p := range top {
		dest := uniquePath(filepath.Join(a.opts.DownloadsDir, filepath.Base(p)))
		if err := os.Rename(p, dest); err != nil {
			return fail(err)
		}
		saved = append(saved, dest)
	}
	a.mu.Lock()
	a.saved[entryID] = saved
	a.mu.Unlock()
	st := base
	st.State, st.Done, st.Paths = "done", dl.RawSize, saved
	a.emit(EventTransfer, st)
	return saved, nil
}

// CancelTransfer stops an upload or download of entryID.
func (a *App) CancelTransfer(entryID string) bool {
	up := a.xfers.cancel("up:" + entryID)
	down := a.xfers.cancel("down:" + entryID)
	return up || down
}

// RevealPath shows a downloaded file in the system file manager. Only paths
// inside the downloads folder are allowed.
func (a *App) RevealPath(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	root, _ := filepath.Abs(a.opts.DownloadsDir)
	if abs != root && !strings.HasPrefix(abs, root+string(os.PathSeparator)) {
		return errors.New("can only open files in the GoTeamWork downloads folder")
	}
	if a.rt != nil {
		a.rt.OpenPath(abs)
	}
	return nil
}

// DownloadsFolder returns where received files are saved.
func (a *App) DownloadsFolder() string { return a.opts.DownloadsDir }

// uniquePath appends " (2)", " (3)"… before the extension until path is free.
func uniquePath(path string) string {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return path
	}
	dir, base := filepath.Split(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 2; ; i++ {
		p := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
	}
}
