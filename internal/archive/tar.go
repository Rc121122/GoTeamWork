// Package archive packs shared files and folders into a tar stream and unpacks
// them safely on the receiving side. Compression is layered on top by the
// transfer package.
package archive

import (
	"archive/tar"
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// bufferSize is used for the tar writer and for file copies. 1 MiB keeps
// syscalls cheap without holding much memory per transfer.
const bufferSize = 1 << 20

// ProgressCallback reports archiving progress. totalBytes is 0 when unknown.
type ProgressCallback func(processedBytes int64, totalBytes int64, currentFile string)

// TarOptions adjusts WriteTar.
type TarOptions struct {
	// Progress is called at most every 100ms.
	Progress ProgressCallback
	// BeforeFile is called with each file's path just before its content is
	// written, so a compressing writer can tell what is coming. When set,
	// WriteTar does not buffer, so the call lines up with the bytes; the
	// writer is expected to buffer itself.
	BeforeFile func(path string)
}

// TarPaths archives files and directories into an uncompressed tar stream.
func TarPaths(paths []string, w io.Writer) error {
	return WriteTar(w, paths, TarOptions{})
}

// TarPathsWithProgress is TarPaths with a progress callback.
func TarPathsWithProgress(paths []string, w io.Writer, progress ProgressCallback) error {
	return WriteTar(w, paths, TarOptions{Progress: progress})
}

// WriteTar archives paths into w. Each top-level path keeps its own base name
// inside the archive, so sharing "/a/photos" produces entries under "photos/".
//
// Only regular files and directories are archived. Symlinks, sockets and
// devices are skipped: following a symlink could leak files outside the
// folder the user chose, and the receiver could not recreate the others.
func WriteTar(w io.Writer, paths []string, opt TarOptions) error {
	var bw *bufio.Writer
	if opt.BeforeFile == nil {
		bw = bufio.NewWriterSize(w, bufferSize)
		w = bw
	}
	tw := tar.NewWriter(w)
	tracker := &progressTracker{cb: opt.Progress, buf: make([]byte, bufferSize)}

	for _, p := range paths {
		if err := addPath(tw, p, tracker, opt.BeforeFile); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if bw != nil {
		return bw.Flush()
	}
	return nil
}

func addPath(tw *tar.Writer, srcPath string, tracker *progressTracker, before func(string)) error {
	baseDir := filepath.Dir(filepath.Clean(srcPath))

	return filepath.WalkDir(srcPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return nil // skip symlinks, devices, sockets
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(baseDir, path)
		if err != nil {
			return err
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if d.IsDir() {
			hdr.Name += "/"
		}
		// Owner names and ids mean nothing on the receiving machine.
		hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}

		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		tracker.file = filepath.Base(path)
		if before != nil {
			before(path)
		}
		// One buffer for every file. Allocating a fresh buffer per file
		// made the garbage collector run every couple of files in folders
		// with thousands of small files.
		_, err = io.CopyBuffer(tracker.wrap(tw), onlyReader{f}, tracker.buf)
		return err
	})
}

// onlyReader hides os.File's WriteTo so io.CopyBuffer uses our buffer.
type onlyReader struct{ io.Reader }

type progressTracker struct {
	buf   []byte
	cb    ProgressCallback
	total int64
	last  time.Time
	file  string
}

func (t *progressTracker) wrap(w io.Writer) io.Writer {
	if t.cb == nil {
		return w
	}
	return writerFunc(func(p []byte) (int, error) {
		n, err := w.Write(p)
		t.total += int64(n)
		if now := time.Now(); now.Sub(t.last) >= 100*time.Millisecond {
			t.last = now
			t.cb(t.total, 0, t.file)
		}
		return n, err
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// ErrUnsafePath is returned by ExtractTar for entries that would land outside
// the destination directory ("zip slip").
var ErrUnsafePath = errors.New("archive entry escapes destination")

// Files up to this size are read into memory and written by a pool of
// goroutines. Creating a file costs far more than writing a few kilobytes,
// most of all on Windows and macOS where antivirus and indexing hook every
// create, so overlapping the creates is what speeds up folders of many
// small files. Larger files are written in place, in order.
const smallFile = 256 << 10

// ExtractTar unpacks an uncompressed tar stream into dest and returns the
// top-level paths it created. Entries that try to escape dest and absolute
// paths are rejected; symlinks and special files are skipped. The archive
// comes from another machine, so nothing in it is trusted.
func ExtractTar(r io.Reader, dest string) ([]string, error) {
	dest, err := filepath.Abs(dest)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return nil, err
	}

	x := newExtractor(dest)
	top, err := x.run(tar.NewReader(r))
	if werr := x.wait(); err == nil {
		err = werr
	}
	return top, err
}

type smallJob struct {
	path string
	perm fs.FileMode
	data []byte
}

type extractor struct {
	dest string
	dirs map[string]bool // directories already created
	jobs chan smallJob
	wg   sync.WaitGroup
	pool sync.Pool

	mu  sync.Mutex
	err error
}

func newExtractor(dest string) *extractor {
	x := &extractor{dest: dest, dirs: map[string]bool{dest: true}, jobs: make(chan smallJob, 64)}
	x.pool.New = func() any { b := make([]byte, 0, smallFile); return &b }
	n := min(max(runtime.GOMAXPROCS(0)*2, 4), 16)
	x.wg.Add(n)
	for range n {
		go func() {
			defer x.wg.Done()
			for j := range x.jobs {
				if x.failed() == nil {
					if err := writeBytes(j.path, j.data, j.perm); err != nil {
						x.setErr(err)
					}
				}
				b := j.data[:0]
				x.pool.Put(&b)
			}
		}()
	}
	return x
}

func (x *extractor) setErr(err error) {
	x.mu.Lock()
	if x.err == nil {
		x.err = err
	}
	x.mu.Unlock()
}

func (x *extractor) failed() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.err
}

func (x *extractor) wait() error {
	close(x.jobs)
	x.wg.Wait()
	return x.failed()
}

func (x *extractor) mkdir(dir string) error {
	if x.dirs[dir] {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	x.dirs[dir] = true
	return nil
}

func (x *extractor) run(tr *tar.Reader) ([]string, error) {
	seen := map[string]bool{}
	var top []string
	copyBuf := make([]byte, bufferSize)

	for {
		if err := x.failed(); err != nil {
			return top, err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return top, nil
		}
		if err != nil {
			return top, err
		}

		name := filepath.FromSlash(hdr.Name)
		if filepath.IsAbs(name) || strings.HasPrefix(hdr.Name, "/") {
			return top, fmt.Errorf("%w: %q", ErrUnsafePath, hdr.Name)
		}
		target := filepath.Join(x.dest, name)
		if target != x.dest && !strings.HasPrefix(target, x.dest+string(os.PathSeparator)) {
			return top, fmt.Errorf("%w: %q", ErrUnsafePath, hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := x.mkdir(target); err != nil {
				return top, err
			}
		case tar.TypeReg:
			if err := x.mkdir(filepath.Dir(target)); err != nil {
				return top, err
			}
			perm := hdr.FileInfo().Mode().Perm()
			if hdr.Size <= smallFile {
				buf := (*x.pool.Get().(*[]byte))[:hdr.Size]
				if _, err := io.ReadFull(tr, buf); err != nil {
					return top, err
				}
				x.jobs <- smallJob{path: target, perm: perm, data: buf}
			} else if err := writeFile(target, tr, perm, copyBuf); err != nil {
				return top, err
			}
		default:
			continue // symlinks, hard links and devices are not recreated
		}

		rel, _ := filepath.Rel(x.dest, target)
		first := strings.Split(filepath.ToSlash(rel), "/")[0]
		if first != "" && first != "." && !seen[first] {
			seen[first] = true
			top = append(top, filepath.Join(x.dest, first))
		}
	}
}

// safePerm keeps read/write bits only: never execute or setuid bits from a
// remote archive.
func safePerm(perm fs.FileMode) fs.FileMode { return (perm & 0o666) | 0o600 }

func writeFile(path string, r io.Reader, perm fs.FileMode, buf []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, safePerm(perm))
	if err != nil {
		return err
	}
	if _, err := io.CopyBuffer(f, onlyReader{r}, buf); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func writeBytes(path string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, safePerm(perm))
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
