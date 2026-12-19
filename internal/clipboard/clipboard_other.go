//go:build !darwin && !windows

package clipboard

import (
	"fmt"

	"golang.design/x/clipboard"
)

// ReadClipboard returns what is on the clipboard: an image, then text.
func ReadClipboard() (*ClipboardItem, error) {
	if err := clipboard.Init(); err != nil { // runs once; later calls are free
		return nil, fmt.Errorf("clipboard unavailable: %w", err)
	}
	// Try to read as image
	if imgData := clipboard.Read(clipboard.FmtImage); len(imgData) > 0 {
		return &ClipboardItem{
			Type:  ClipboardImage,
			Image: imgData,
		}, nil
	}

	// Try to read as text
	if textData := clipboard.Read(clipboard.FmtText); len(textData) > 0 {
		text := string(textData)
		return &ClipboardItem{
			Type: ClipboardText,
			Text: text,
		}, nil
	}

	return nil, fmt.Errorf("no supported clipboard content found")
}
