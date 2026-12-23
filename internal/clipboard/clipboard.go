// Package clipboard reads and writes the system clipboard, including file
// lists copied in Finder or Explorer, which the cross-platform library
// cannot see.
package clipboard

import (
	"errors"
	"time"

	xclip "golang.design/x/clipboard"
)

// ClipboardItemType says what the clipboard holds.
type ClipboardItemType string

const (
	ClipboardText  ClipboardItemType = "text"
	ClipboardImage ClipboardItemType = "image"
	ClipboardFile  ClipboardItemType = "file"
)

// ClipboardItem is what ReadClipboard found.
type ClipboardItem struct {
	Type  ClipboardItemType `json:"type"`
	Text  string            `json:"text,omitempty"`
	Image []byte            `json:"image,omitempty"` // PNG
	Files []string          `json:"files,omitempty"` // absolute paths
}

// ClipboardCacheTTL is how long a captured item stays available for the
// share HUD.
const ClipboardCacheTTL = 8 * time.Second

// Init prepares the clipboard library. It fails on Linux without a display.
func Init() error { return xclip.Init() }

// Watch reports clipboard changes until done is closed. On macOS and
// Windows it polls the system's change counter five times a second, which
// is cheap (no content is read) and also catches copied files; elsewhere it
// relies on the library's text and image watchers.
func Watch(done <-chan struct{}) <-chan struct{} {
	out := make(chan struct{}, 1)
	if last, ok := changeCount(); ok {
		go func() {
			t := time.NewTicker(200 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-t.C:
					n, _ := changeCount()
					if n == last {
						continue
					}
					last = n
					select {
					case out <- struct{}{}:
					default:
					}
				}
			}
		}()
		return out
	}
	ctx, cancel := doneContext(done)
	text := xclip.Watch(ctx, xclip.FmtText)
	img := xclip.Watch(ctx, xclip.FmtImage)
	go func() {
		defer cancel()
		for {
			select {
			case <-done:
				return
			case _, ok := <-text:
				if !ok {
					return
				}
			case _, ok := <-img:
				if !ok {
					return
				}
			}
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}()
	return out
}

// Concealed reports whether the app that put the current item on the
// clipboard marked it as private, as password managers do, so it must not be
// shared. known is false where the platform gives no way to tell.
func Concealed() (private, known bool) { return concealed() }

// ErrNoFileCopy means this platform cannot put files on the clipboard.
var ErrNoFileCopy = errors.New("this system cannot put files on the clipboard")

// WriteFiles puts references to the files at paths on the clipboard, so
// Paste in a file manager or app inserts the files.
func WriteFiles(paths []string) error {
	if len(paths) == 0 {
		return errors.New("no files")
	}
	return writeFiles(paths)
}

// WriteText puts text on the system clipboard.
func WriteText(s string) error {
	if err := xclip.Init(); err != nil {
		return err
	}
	xclip.Write(xclip.FmtText, []byte(s))
	return nil
}

// WriteImage puts a PNG image on the system clipboard.
func WriteImage(png []byte) error {
	if len(png) == 0 {
		return errors.New("empty image")
	}
	if err := xclip.Init(); err != nil {
		return err
	}
	xclip.Write(xclip.FmtImage, png)
	return nil
}
