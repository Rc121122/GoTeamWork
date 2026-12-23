// Package transfer moves shared files between machines as one stream:
// a tar of the chosen files and folders, cut into frames that are each
// compressed with zstd or sent raw (see frames.go).
//
// Why this design:
//
//   - One stream, no temp files. The sharer packs straight from its disk into
//     the HTTP upload and the receiver unpacks straight from the download, so
//     each byte is read once and written once. The old code copied files to a
//     temp folder, archived them into a second temp file, then uploaded.
//   - zstd instead of gzip. On a gigabit LAN (about 110 MB/s) gzip is slower
//     than the wire, so it makes transfers slower. zstd at its fast levels
//     outruns the wire and still shrinks text, code and documents 3 to 4x.
//   - Compress only what can shrink, on every core, and only as hard as the
//     network makes worthwhile. See frames.go.
//   - The host never recompresses. It stores the stream as uploaded and
//     serves it as is, so a share costs the host only disk I/O.
package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Rc121122/GoTeamWork/internal/archive"
	"github.com/Rc121122/GoTeamWork/internal/model"
)

// Identity is the encoding of a plain tar stream. The app sends Frames;
// Identity remains for tests and tools.
const Identity = ""

// Progress reports bytes processed so far and the expected total (0 when
// unknown). It is called at most every 100ms.
type Progress func(done, total int64)

// Scan lists the top-level entries the user picked, with folder sizes summed.
// Symlinks and special files are ignored, matching what Pack sends.
func Scan(paths []string) ([]model.FileEntry, int64, error) {
	var entries []model.FileEntry
	var total int64
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, 0, err
		}
		e := model.FileEntry{Name: filepath.Base(p), Dir: info.IsDir()}
		if info.IsDir() {
			err = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
				if err != nil || !d.Type().IsRegular() {
					return err
				}
				fi, err := d.Info()
				if err == nil {
					e.Size += fi.Size()
				}
				return err
			})
			if err != nil {
				return nil, 0, err
			}
		} else if info.Mode().IsRegular() {
			e.Size = info.Size()
		} else {
			continue
		}
		total += e.Size
		entries = append(entries, e)
	}
	if len(entries) == 0 {
		return nil, 0, errors.New("nothing to share")
	}
	return entries, total, nil
}

// compressedExt lists formats that are already compressed; zstd would only
// burn CPU on them. Anything not listed is tried, and a quick trial
// compression catches what this list misses.
var compressedExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true, ".avif": true,
	".mp4": true, ".mov": true, ".mkv": true, ".webm": true, ".avi": true, ".m4v": true,
	".mp3": true, ".m4a": true, ".aac": true, ".ogg": true, ".opus": true, ".flac": true,
	".zip": true, ".gz": true, ".tgz": true, ".bz2": true, ".xz": true, ".zst": true, ".7z": true, ".rar": true,
	".dmg": true, ".pkg": true, ".apk": true, ".jar": true, ".docx": true, ".xlsx": true, ".pptx": true,
	".pdf": true, ".woff": true, ".woff2": true,
}

// worthCompressing guesses from the name whether a file can shrink.
func worthCompressing(path string) bool {
	return !compressedExt[strings.ToLower(filepath.Ext(path))]
}

// Pack writes paths to w as a tar stream with the given encoding (Frames
// or Identity). total is only used for progress reports and may be 0.
func Pack(ctx context.Context, w io.Writer, paths []string, encoding string, total int64, progress Progress) error {
	return PackWith(ctx, w, paths, encoding, total, progress, FrameOptions{})
}

// PackWith is Pack with frame options, for benchmarks and tests.
func PackWith(ctx context.Context, w io.Writer, paths []string, encoding string, total int64, progress Progress, opt FrameOptions) error {
	var cb archive.ProgressCallback
	if progress != nil {
		cb = func(done, _ int64, _ string) { progress(done, total) }
	}
	w = ctxWriter{ctx, w}

	switch encoding {
	case Identity:
		return archive.TarPathsWithProgress(paths, w, cb)
	case Frames:
		fw, err := NewFrameWriter(w, opt)
		if err != nil {
			return err
		}
		err = archive.WriteTar(fw, paths, archive.TarOptions{
			Progress:   cb,
			BeforeFile: func(path string) { fw.Hint(worthCompressing(path)) },
		})
		if cerr := fw.Close(); err == nil {
			err = cerr
		}
		return err
	default:
		return fmt.Errorf("unknown encoding %q", encoding)
	}
}

// Unpack reads a stream written by Pack and extracts it into dest, returning
// the top-level paths it created. Progress counts bytes of the unpacked tar
// stream against total, so it is the same whatever the encoding.
func Unpack(ctx context.Context, r io.Reader, encoding, dest string, total int64, progress Progress) ([]string, error) {
	r = ctxReader{ctx, r}
	switch encoding {
	case Identity:
		return archive.ExtractTar(&countingReader{r: r, total: total, progress: progress}, dest)
	case Frames:
		fr, err := NewFrameReader(r, 0)
		if err != nil {
			return nil, err
		}
		defer fr.Close()
		return archive.ExtractTar(&countingReader{r: fr, total: total, progress: progress}, dest)
	default:
		return nil, fmt.Errorf("unknown encoding %q", encoding)
	}
}

type ctxWriter struct {
	ctx context.Context
	w   io.Writer
}

func (c ctxWriter) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.w.Write(p)
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// countingReader reports progress on the bytes it passes on.
type countingReader struct {
	r        io.Reader
	done     int64
	total    int64
	progress Progress
	ticks    int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.done += int64(n)
	if c.progress != nil {
		c.ticks++
		if c.ticks%64 == 0 || err != nil {
			c.progress(c.done, c.total)
		}
	}
	return n, err
}
