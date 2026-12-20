package transfer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func textBytes(n int) []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "line %d: user=u_%d path=/api/rooms/%d status=200\n", i, i%97, i%13)
	}
	return b.Bytes()[:n]
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func packFrames(t *testing.T, w io.Writer, paths []string, opt FrameOptions) FrameStats {
	t.Helper()
	fw, err := NewFrameWriter(w, opt)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		fw.Hint(worthCompressing(p))
		if _, err := io.Copy(fw, f); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	if err := fw.Close(); err != nil {
		t.Fatal(err)
	}
	return fw.Stats()
}

func TestFramesCompressOnlyWhatShrinks(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "clip.mp4")   // skipped by name
	secret := filepath.Join(dir, "vault.bin") // unknown name, caught by the trial
	notes := filepath.Join(dir, "notes.log")  // compressed
	write(t, video, randomBytes(3*ChunkSize))
	write(t, secret, randomBytes(3*ChunkSize))
	write(t, notes, textBytes(3*ChunkSize))

	var wire bytes.Buffer
	st := packFrames(t, &wire, []string{video, secret, notes}, FrameOptions{})
	if st.RawChunks < 6 || st.ByLevel[0]+st.ByLevel[1] < 3 {
		t.Fatalf("stats = %+v, want 6 raw and 3 compressed chunks", st)
	}

	fr, err := NewFrameReader(&wire, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer fr.Close()
	got, err := io.ReadAll(fr)
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	for _, p := range []string{video, secret, notes} {
		b, _ := os.ReadFile(p)
		want = append(want, b...)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("decoded stream differs")
	}
}

// slowWriter stands in for a slow network.
type slowWriter struct{ delay time.Duration }

func (s slowWriter) Write(p []byte) (int, error) { time.Sleep(s.delay); return len(p), nil }

func TestFramesRaiseLevelWhenNetworkIsSlow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.log")
	write(t, path, textBytes(32*ChunkSize))
	st := packFrames(t, slowWriter{60 * time.Millisecond}, []string{path}, FrameOptions{Workers: 2})
	if st.ByLevel[1] == 0 {
		t.Fatalf("level never rose on a slow link: %+v", st)
	}
}

func TestFramesRejectTruncatedAndHostileStreams(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.log")
	write(t, path, textBytes(2*ChunkSize+123))
	var wire bytes.Buffer
	packFrames(t, &wire, []string{path}, FrameOptions{})
	good := wire.Bytes()

	read := func(b []byte) error {
		fr, err := NewFrameReader(bytes.NewReader(b), 0)
		if err != nil {
			return err
		}
		defer fr.Close()
		_, err = io.ReadAll(fr)
		return err
	}
	if err := read(good); err != nil {
		t.Fatalf("good stream: %v", err)
	}
	// Missing end frame.
	if err := read(good[:len(good)-5]); !errors.Is(err, ErrBadFrame) {
		t.Fatalf("truncated: %v", err)
	}
	// A chunk claiming to be larger than allowed.
	huge := []byte{kindRaw, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(huge[1:], MaxChunkSize+1)
	if err := read(huge); !errors.Is(err, ErrBadFrame) {
		t.Fatalf("oversized: %v", err)
	}
	// A zstd frame whose content does not match its declared size.
	bad := append([]byte(nil), good...)
	binary.BigEndian.PutUint32(bad[1:5], 1000)
	if err := read(bad); !errors.Is(err, ErrBadFrame) {
		t.Fatalf("size mismatch: %v", err)
	}
	// Unknown kind.
	if err := read([]byte{7, 0, 0, 0, 1, 'x'}); !errors.Is(err, ErrBadFrame) {
		t.Fatalf("unknown kind: %v", err)
	}
}

func TestUnpackManySmallFiles(t *testing.T) {
	src := filepath.Join(t.TempDir(), "proj")
	for i := range 600 {
		write(t, filepath.Join(src, fmt.Sprintf("pkg%d", i%17), fmt.Sprintf("f%d.go", i)),
			[]byte(strings.Repeat(fmt.Sprintf("// file %d\n", i), i%50+1)))
	}
	write(t, filepath.Join(src, "big.bin"), randomBytes(600<<10)) // written in place, not pooled
	var wire bytes.Buffer
	if err := Pack(context.Background(), &wire, []string{src}, Frames, 0, nil); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if _, err := Unpack(context.Background(), &wire, Frames, dest, 0, nil); err != nil {
		t.Fatal(err)
	}
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(filepath.Dir(src), p)
		want, _ := os.ReadFile(p)
		got, err := os.ReadFile(filepath.Join(dest, rel))
		if err != nil || !bytes.Equal(got, want) {
			return fmt.Errorf("%s differs: %v", rel, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
