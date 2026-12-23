package model

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"slices"
)

// Kind names a Body type on the wire.
type Kind string

const (
	KindChat  Kind = "chat"  // a chat message typed in the room
	KindText  Kind = "text"  // shared clipboard text
	KindImage Kind = "image" // shared clipboard image
	KindFiles Kind = "files" // shared files or folders
	// KindRemoved replaces an item its sharer took back. Clients cannot post
	// it; only the host sets it (see Removed).
	KindRemoved Kind = "removed"
)

// Body is the content of a room timeline entry.
//
// Each content type implements the same small interface, so the history,
// the server and the client handle them uniformly, and adding a new kind
// means adding one type plus one line in the registry below. The interface is
// sealed (it has an unexported method) so only this package can add kinds,
// which keeps the wire format under control.
type Body interface {
	// Kind identifies the type in JSON and in the frontend.
	Kind() Kind
	// Preview is a short, single-line description for lists and HUDs.
	Preview() string
	// Normalize cleans untrusted input in place and rejects invalid content.
	// The host calls it on everything a client sends.
	Normalize() error
	// clone returns a deep copy, so stored entries are never shared.
	clone() Body
}

// ErrInvalidBody wraps every validation error from Normalize.
var ErrInvalidBody = errors.New("invalid content")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalidBody}, args...)...)
}

// registry maps a Kind to a constructor for decoding.
var registry = map[Kind]func() Body{
	KindChat:    func() Body { return &Chat{} },
	KindText:    func() Body { return &Text{} },
	KindImage:   func() Body { return &Image{} },
	KindFiles:   func() Body { return &Files{} },
	KindRemoved: func() Body { return &Removed{} },
}

// NewBody returns an empty Body for kind, or false if the kind is unknown.
func NewBody(kind Kind) (Body, bool) {
	f, ok := registry[kind]
	if !ok {
		return nil, false
	}
	return f(), true
}

// --- chat ----------------------------------------------------------------

// Chat is a message typed into the room's chat.
type Chat struct {
	Text string `json:"text"`
}

func (*Chat) Kind() Kind        { return KindChat }
func (c *Chat) Preview() string { return firstLine(c.Text, 80) }
func (c *Chat) clone() Body     { d := *c; return &d }
func (c *Chat) Normalize() error {
	c.Text = sanitizeChatMessage(c.Text)
	if c.Text == "" {
		return invalid("message cannot be empty")
	}
	return nil
}

// --- removed ---------------------------------------------------------------

// Removed stands in for an item its sharer took back, for example right
// after the clipboard gopher shared something by mistake. The content is
// gone from the host; Was keeps the original kind so lists can say what it
// was.
type Removed struct {
	Was Kind `json:"was"`
}

func (*Removed) Kind() Kind        { return KindRemoved }
func (r *Removed) Preview() string { return "Removed by its sharer" }
func (r *Removed) clone() Body     { d := *r; return &d }

// Normalize always fails: only the host may remove an item.
func (*Removed) Normalize() error { return invalid("cannot post a removed item") }

// --- text ----------------------------------------------------------------

// Text is clipboard text shared with the room. Unlike chat it keeps
// indentation and may be long.
type Text struct {
	Text string `json:"text"`
}

func (*Text) Kind() Kind        { return KindText }
func (t *Text) Preview() string { return firstLine(t.Text, 80) }
func (t *Text) clone() Body     { d := *t; return &d }
func (t *Text) Normalize() error {
	t.Text = sanitizeClipboardText(t.Text)
	if t.Text == "" {
		return invalid("nothing to share")
	}
	return nil
}

// --- image ---------------------------------------------------------------

// MaxImageBytes bounds a shared image. Bigger images should be shared as a
// file, which streams instead of travelling inside JSON.
const MaxImageBytes = 16 << 20

// Image is a clipboard image, always PNG.
type Image struct {
	PNG    []byte `json:"png"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func (*Image) Kind() Kind        { return KindImage }
func (i *Image) Preview() string { return fmt.Sprintf("Image %d×%d", i.Width, i.Height) }
func (i *Image) clone() Body     { d := *i; d.PNG = slices.Clone(i.PNG); return &d }

// Normalize checks that the bytes really are a PNG and records its size from
// the file itself rather than trusting the sender.
func (i *Image) Normalize() error {
	if len(i.PNG) == 0 {
		return invalid("image is empty")
	}
	if len(i.PNG) > MaxImageBytes {
		return invalid("image is larger than %d MB; share it as a file instead", MaxImageBytes>>20)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(i.PNG))
	if err != nil {
		return invalid("image is not a valid PNG")
	}
	i.Width, i.Height = cfg.Width, cfg.Height
	return nil
}

// --- files ---------------------------------------------------------------

// FileStatus tracks the upload of a Files body's content to the host.
type FileStatus string

const (
	FilePending FileStatus = "pending" // listed, content still uploading
	FileReady   FileStatus = "ready"   // content stored on the host
	FileFailed  FileStatus = "failed"  // upload failed; see Error
)

// MaxFileEntries bounds how many top-level items one share may list.
const MaxFileEntries = 500

// FileEntry describes one shared file or folder (top level only).
type FileEntry struct {
	Name string `json:"name"`
	Size int64  `json:"size"` // total bytes, folders included
	Dir  bool   `json:"dir,omitempty"`
}

// Files is a share of one or more files or folders. The listing travels in
// the timeline; the content is uploaded separately as a stream (see the
// transfer package) and Status turns ready when the host has all of it.
type Files struct {
	Entries   []FileEntry `json:"entries"`
	TotalSize int64       `json:"totalSize"`
	Status    FileStatus  `json:"status"`
	Error     string      `json:"error,omitempty"`
	// Encoding is how the stored stream is encoded ("frames" or ""), and
	// StoredSize its size on the host. Both are set by the host on upload.
	Encoding   string `json:"encoding,omitempty"`
	StoredSize int64  `json:"storedSize,omitempty"`
}

func (*Files) Kind() Kind { return KindFiles }
func (f *Files) clone() Body {
	d := *f
	d.Entries = slices.Clone(f.Entries)
	return &d
}

// Single reports whether the share is exactly one regular file.
func (f *Files) Single() bool { return len(f.Entries) == 1 && !f.Entries[0].Dir }

func (f *Files) Preview() string {
	switch {
	case len(f.Entries) == 0:
		return "Files"
	case f.Single():
		return f.Entries[0].Name
	case len(f.Entries) == 1:
		return f.Entries[0].Name + "/"
	default:
		return fmt.Sprintf("%s and %d more", f.Entries[0].Name, len(f.Entries)-1)
	}
}

// Normalize cleans names, recomputes the total and resets host-owned fields:
// a client cannot claim its own share is already ready.
func (f *Files) Normalize() error {
	if len(f.Entries) == 0 {
		return invalid("no files to share")
	}
	if len(f.Entries) > MaxFileEntries {
		return invalid("too many items (max %d)", MaxFileEntries)
	}
	f.TotalSize = 0
	for i := range f.Entries {
		e := &f.Entries[i]
		e.Name = CleanFileName(e.Name)
		if e.Size < 0 {
			return invalid("negative size")
		}
		f.TotalSize += e.Size
	}
	f.Status, f.Error, f.Encoding, f.StoredSize = FilePending, "", "", 0
	return nil
}

func firstLine(s string, max int) string {
	if i := bytes.IndexByte([]byte(s), '\n'); i >= 0 {
		s = s[:i] + " …"
	}
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}
