// Package transfer moves shared files between machines as one stream:
// a tar of the chosen files and folders, compressed with zstd when that helps.
//
// Why this design:
//
//   - One stream, no temp files. The sharer packs straight from its disk into
//     the HTTP upload and the receiver unpacks straight from the download, so
//     each byte is read once and written once. The old code copied files to a
//     temp folder, archived them into a second temp file, then uploaded.
//   - zstd instead of gzip. On a gigabit LAN (about 110 MB/s) gzip is slower
//     than the wire, so it makes transfers slower. zstd at its fastest level
//     runs several times faster than the wire on one core and still shrinks
//     text, code and documents a lot.
//   - Skip compression when it cannot help. Photos, videos and archives are
//     already compressed; if every file is such a type the stream goes out
//     uncompressed and no CPU is spent.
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
	"runtime"
	"strings"

	"github.com/klauspost/compress/zstd"

	"github.com/Rc121122/GoTeamWork/internal/archive"
	"github.com/Rc121122/GoTeamWork/internal/model"
)

// Encodings of a transfer stream.
const (
	Identity = ""     // plain tar
	Zstd     = "zstd" // tar compressed with zstd
)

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
// burn CPU on them.
var compressedExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true, ".avif": true,
	".mp4": true, ".mov": true, ".mkv": true, ".webm": true, ".avi": true, ".m4v": true,
	".mp3": true, ".m4a": true, ".aac": true, ".ogg": true, ".opus": true, ".flac": true,
	".zip": true, ".gz": true, ".tgz": true, ".bz2": true, ".xz": true, ".zst": true, ".7z": true, ".rar": true,
	".dmg": true, ".pkg": true, ".apk": true, ".jar": true, ".docx": true, ".xlsx": true, ".pptx": true,
	".pdf": true,
}

// ChooseEncoding returns Identity when at least 90% of the bytes are in
// formats that are already compressed, and Zstd otherwise.
func ChooseEncoding(paths []string) string {
	var compressed, total int64
	count := func(path string, size int64) {
		total += size
		if compressedExt[strings.ToLower(filepath.Ext(path))] {
			compressed += size
		}
	}
	for _, p := range paths {
		_ = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			if fi, err := d.Info(); err == nil {
				count(path, fi.Size())
			}
			return nil
		})
	}
	if total > 0 && compressed*10 >= total*9 {
		return Identity
	}
	return Zstd
}

// Pack writes paths to w as a tar stream with the given encoding. total is
// only used for progress reports and may be 0.
func Pack(ctx context.Context, w io.Writer, paths []string, encoding string, total int64, progress Progress) error {
	var cb archive.ProgressCallback
	if progress != nil {
		cb = func(done, _ int64, _ string) { progress(done, total) }
	}
	w = ctxWriter{ctx, w}

	switch encoding {
	case Identity:
		return archive.TarPathsWithProgress(paths, w, cb)
	case Zstd:
		enc, err := zstd.NewWriter(w,
			zstd.WithEncoderLevel(zstd.SpeedFastest),
			zstd.WithEncoderConcurrency(runtime.GOMAXPROCS(0)),
			zstd.WithEncoderCRC(true), // detect corruption on the receiver
		)
		if err != nil {
			return err
		}
		if err := archive.TarPathsWithProgress(paths, enc, cb); err != nil {
			enc.Close()
			return err
		}
		return enc.Close()
	default:
		return fmt.Errorf("unknown encoding %q", encoding)
	}
}

// maxWindow caps the decoder's memory use against hostile streams. Our own
// encoder at SpeedFastest uses a much smaller window.
const maxWindow = 64 << 20

// Unpack reads a stream written by Pack and extracts it into dest, returning
// the top-level paths it created. total is only used for progress reports.
func Unpack(ctx context.Context, r io.Reader, encoding, dest string, total int64, progress Progress) ([]string, error) {
	r = &countingReader{r: ctxReader{ctx, r}, total: total, progress: progress}
	switch encoding {
	case Identity:
		return archive.ExtractTar(r, dest)
	case Zstd:
		dec, err := zstd.NewReader(r, zstd.WithDecoderMaxWindow(maxWindow), zstd.WithDecoderConcurrency(0))
		if err != nil {
			return nil, err
		}
		defer dec.Close()
		return archive.ExtractTar(dec, dest)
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

// countingReader reports progress on the bytes read from the network, which
// is what the user waits for.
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
