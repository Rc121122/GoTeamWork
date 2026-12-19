// Package archive packs shared files and folders into a tar stream and unpacks
// them safely on the receiving side.
//
// Tar is used without compression on purpose: most shared payloads (images,
// videos, zips) are already compressed, and on a LAN the CPU time spent
// compressing costs more than the bytes it saves.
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
	"strings"
	"time"
)

// bufferSize is used for both the tar writer and per-file reads. 1 MiB keeps
// syscalls cheap without holding hundreds of megabytes per transfer.
const bufferSize = 1 << 20

// ProgressCallback reports archiving progress. totalBytes is 0 when unknown.
type ProgressCallback func(processedBytes int64, totalBytes int64, currentFile string)

// TarPaths archives files and directories into an uncompressed tar stream.
func TarPaths(paths []string, w io.Writer) error {
	return TarPathsWithProgress(paths, w, nil)
}

// TarPathsWithProgress archives like TarPaths and reports progress at most
// every 100ms. Each top-level path keeps its own base name inside the archive,
// so sharing "/a/photos" produces entries under "photos/".
//
// Only regular files and directories are archived. Symlinks, sockets and
// devices are skipped: following a symlink could leak files outside the
// folder the user chose, and the receiver could not recreate the others.
func TarPathsWithProgress(paths []string, w io.Writer, progress ProgressCallback) error {
	bw := bufio.NewWriterSize(w, bufferSize)
	tw := tar.NewWriter(bw)
	tracker := &progressTracker{cb: progress}

	for _, p := range paths {
		if err := addPath(tw, p, tracker); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return bw.Flush()
}

func addPath(tw *tar.Writer, srcPath string, tracker *progressTracker) error {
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
		_, err = io.Copy(tracker.wrap(tw), bufio.NewReaderSize(f, bufferSize))
		return err
	})
}

type progressTracker struct {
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

	tr := tar.NewReader(r)
	seen := map[string]bool{}
	var top []string

	for {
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
		target := filepath.Join(dest, name)
		if target != dest && !strings.HasPrefix(target, dest+string(os.PathSeparator)) {
			return top, fmt.Errorf("%w: %q", ErrUnsafePath, hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return top, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return top, err
			}
			if err := writeFile(target, tr, hdr.FileInfo().Mode().Perm()); err != nil {
				return top, err
			}
		default:
			continue // symlinks, hard links and devices are not recreated
		}

		rel, _ := filepath.Rel(dest, target)
		first := strings.Split(filepath.ToSlash(rel), "/")[0]
		if first != "" && first != "." && !seen[first] {
			seen[first] = true
			top = append(top, filepath.Join(dest, first))
		}
	}
}

func writeFile(path string, r io.Reader, perm fs.FileMode) error {
	// Never keep execute or setuid bits from a remote archive.
	perm = (perm & 0o666) | 0o600
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
