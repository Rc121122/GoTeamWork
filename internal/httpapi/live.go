package httpapi

// Live relay: a receiver may start downloading a share while the sharer is
// still uploading it. The host writes the upload to disk as it arrives and
// each live download reads the same file, waiting at its end for more bytes.
//
// Without this, a transfer through the host takes the upload time plus the
// download time, and the receiver has to wait for "ready" before even
// starting. With it, both legs run at once and the receiver can unpack
// while the sharer is still packing.

import (
	"context"
	"io"
	"os"
	"sync"
	"time"
)

// liveUpload is one upload in progress.
type liveUpload struct {
	path     string
	encoding string

	mu      sync.Mutex
	size    int64
	done    bool // finished successfully
	failed  bool
	changed chan struct{} // closed and replaced on every change
}

func (l *liveUpload) state() (size int64, done, failed bool, changed <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.size, l.done, l.failed, l.changed
}

func (l *liveUpload) update(f func()) {
	l.mu.Lock()
	f()
	close(l.changed)
	l.changed = make(chan struct{})
	l.mu.Unlock()
}

// Write records bytes that reached the disk.
func (l *liveUpload) wrote(n int) { l.update(func() { l.size += int64(n) }) }

// liveRegistry tracks uploads in progress by entry ID.
type liveRegistry struct {
	mu      sync.Mutex
	uploads map[string]*liveUpload
	changed chan struct{}
}

func newLiveRegistry() *liveRegistry {
	return &liveRegistry{uploads: map[string]*liveUpload{}, changed: make(chan struct{})}
}

// start registers an upload. It fails if one is already running for the
// entry.
func (r *liveRegistry) start(entryID, path, encoding string) (*liveUpload, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, busy := r.uploads[entryID]; busy {
		return nil, false
	}
	l := &liveUpload{path: path, encoding: encoding, changed: make(chan struct{})}
	r.uploads[entryID] = l
	close(r.changed)
	r.changed = make(chan struct{})
	return l, true
}

func (r *liveRegistry) remove(entryID string, l *liveUpload) {
	r.mu.Lock()
	if r.uploads[entryID] == l {
		delete(r.uploads, entryID)
	}
	r.mu.Unlock()
}

// wait returns the upload for entryID, waiting up to timeout for it to
// start: a receiver can ask for a share in the moment between the sharer
// posting it and starting the upload.
func (r *liveRegistry) wait(ctx context.Context, entryID string, timeout time.Duration) *liveUpload {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		r.mu.Lock()
		l, ch := r.uploads[entryID], r.changed
		r.mu.Unlock()
		if l != nil {
			return l
		}
		select {
		case <-ch:
		case <-deadline.C:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// liveFileWriter writes to the upload file and wakes waiting readers.
type liveFileWriter struct {
	f *os.File
	l *liveUpload
}

func (w liveFileWriter) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	if n > 0 {
		w.l.wrote(n)
	}
	return n, err
}

// errLiveFailed means the sharer's upload broke off.
var errLiveFailed = io.ErrUnexpectedEOF

// follow copies the upload file to w as it grows, until the upload ends.
func (l *liveUpload) follow(ctx context.Context, w io.Writer, flush func()) error {
	f, err := os.Open(l.path)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 1<<20)
	var sent int64
	for {
		size, done, failed, changed := l.state()
		if failed {
			return errLiveFailed
		}
		for sent < size {
			n, err := f.ReadAt(buf[:min(int64(len(buf)), size-sent)], sent)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					return werr
				}
				sent += int64(n)
			}
			if err != nil && err != io.EOF {
				return err
			}
			if n == 0 {
				break // size said more, the file not yet; wait for the next change
			}
		}
		if done {
			return nil
		}
		flush()
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
