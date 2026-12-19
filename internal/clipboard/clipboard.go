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

// Watch reports text and image changes until done is closed. File copies are
// not reported by the library on every platform; callers also poll.
func Watch(done <-chan struct{}) <-chan struct{} {
	out := make(chan struct{}, 1)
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
