package transfer

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t testing.TB, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScan(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "dir", "a.txt"), []byte("12345"))
	write(t, filepath.Join(src, "dir", "sub", "b.txt"), []byte("123"))
	write(t, filepath.Join(src, "c.txt"), []byte("12"))

	entries, total, err := Scan([]string{filepath.Join(src, "dir"), filepath.Join(src, "c.txt")})
	if err != nil {
		t.Fatal(err)
	}
	if total != 10 || len(entries) != 2 {
		t.Fatalf("Scan = %+v total %d", entries, total)
	}
	if !entries[0].Dir || entries[0].Size != 8 || entries[1].Name != "c.txt" {
		t.Fatalf("entries = %+v", entries)
	}
	if _, _, err := Scan([]string{filepath.Join(src, "missing")}); err == nil {
		t.Fatal("expected error for missing path")
	}
}

func TestChooseEncoding(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "movie.mp4"), make([]byte, 1000))
	write(t, filepath.Join(src, "notes.txt"), make([]byte, 50))
	if got := ChooseEncoding([]string{filepath.Join(src, "movie.mp4"), filepath.Join(src, "notes.txt")}); got != Identity {
		t.Fatalf("mostly video: got %q", got)
	}
	write(t, filepath.Join(src, "big.log"), make([]byte, 1000))
	if got := ChooseEncoding([]string{src}); got != Zstd {
		t.Fatalf("half text: got %q", got)
	}
}

func TestRoundTrip(t *testing.T) {
	for _, enc := range []string{Identity, Zstd} {
		t.Run("enc="+enc, func(t *testing.T) {
			src := t.TempDir()
			text := []byte(strings.Repeat("GoTeamWork shares text well. ", 2000))
			random := make([]byte, 100_000)
			rand.Read(random)
			write(t, filepath.Join(src, "proj", "readme.md"), text)
			write(t, filepath.Join(src, "proj", "bin", "blob"), random)
			write(t, filepath.Join(src, "one.txt"), []byte("one"))

			paths := []string{filepath.Join(src, "proj"), filepath.Join(src, "one.txt")}
			var wire bytes.Buffer
			var packed int64
			err := Pack(context.Background(), &wire, paths, enc, 0, func(done, _ int64) { packed = done })
			if err != nil {
				t.Fatal(err)
			}
			if packed == 0 {
				t.Fatal("no pack progress reported")
			}
			if enc == Zstd && wire.Len() > len(text)+len(random) {
				t.Fatalf("zstd stream %d bytes is not smaller than input", wire.Len())
			}

			dest := t.TempDir()
			top, err := Unpack(context.Background(), &wire, enc, dest, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(top) != 2 {
				t.Fatalf("top = %v", top)
			}
			got, _ := os.ReadFile(filepath.Join(dest, "proj", "bin", "blob"))
			if !bytes.Equal(got, random) {
				t.Fatal("binary content changed")
			}
			got, _ = os.ReadFile(filepath.Join(dest, "proj", "readme.md"))
			if !bytes.Equal(got, text) {
				t.Fatal("text content changed")
			}
		})
	}
}

func TestUnpackDetectsCorruption(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "a.txt"), []byte(strings.Repeat("abc", 10000)))
	var wire bytes.Buffer
	if err := Pack(context.Background(), &wire, []string{filepath.Join(src, "a.txt")}, Zstd, 0, nil); err != nil {
		t.Fatal(err)
	}
	b := wire.Bytes()
	b[len(b)/2] ^= 0xFF
	if _, err := Unpack(context.Background(), bytes.NewReader(b), Zstd, t.TempDir(), 0, nil); err == nil {
		t.Fatal("corrupted stream was accepted")
	}
}

func TestPackStopsOnCancel(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "a.bin"), make([]byte, 4<<20))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Pack(ctx, io.Discard, []string{filepath.Join(src, "a.bin")}, Identity, 0, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestUnknownEncoding(t *testing.T) {
	if err := Pack(context.Background(), io.Discard, nil, "brotli", 0, nil); err == nil {
		t.Fatal("Pack accepted unknown encoding")
	}
	if _, err := Unpack(context.Background(), bytes.NewReader(nil), "brotli", t.TempDir(), 0, nil); err == nil {
		t.Fatal("Unpack accepted unknown encoding")
	}
}

// BenchmarkPack compares encodings on mixed, mostly-text content. Run with
// go test -bench Pack ./internal/transfer to see throughput on your machine.
func BenchmarkPack(b *testing.B) {
	src := b.TempDir()
	line := []byte("func main() { fmt.Println(\"hello, GoTeamWork\") } // some source code\n")
	text := bytes.Repeat(line, (32<<20)/len(line))
	write(b, filepath.Join(src, "code.txt"), text)
	for _, enc := range []string{Identity, Zstd} {
		b.Run("enc="+enc, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			var out countingWriter
			for i := 0; i < b.N; i++ {
				out = 0
				if err := Pack(context.Background(), &out, []string{filepath.Join(src, "code.txt")}, enc, 0, nil); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(out)/float64(len(text)), "ratio")
		})
	}
}

type countingWriter int64

func (c *countingWriter) Write(p []byte) (int, error) {
	*c += countingWriter(len(p))
	return len(p), nil
}
