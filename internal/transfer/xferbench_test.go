//go:build xferbench

// Transfer benchmark. Not part of the normal test run:
//
//	go test -tags xferbench -run TestXferBench -v -timeout 1h ./internal/transfer \
//	    -args -data /path/to/datasets
//
// Each subfolder of -data is one dataset. For each dataset and variant it
// reports the sender's CPU time to pack, the receiver's CPU time to unpack,
// the bytes on the wire, and the end-to-end time through a link throttled to
// each -bw (MB/s), where packing, sending and unpacking overlap as they do in
// the app.
package transfer

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

var (
	dataDir = flag.String("data", "", "folder of datasets, one per subfolder")
	bwList  = flag.String("bw", "25,110", "link speeds to simulate, MB/s")
	only    = flag.String("variants", "", "comma-separated variants to run (default all)")
)

type variant struct {
	name string
	pack func(ctx context.Context, w io.Writer, paths []string) (encoding string, err error)
}

func cpuTime() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

type countWriter struct{ n int64 }

func (c *countWriter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

// throttled limits writes to bw bytes per second.
type throttled struct {
	w     io.Writer
	bw    float64
	start time.Time
	sent  int64
}

func (t *throttled) Write(p []byte) (int, error) {
	if t.start.IsZero() {
		t.start = time.Now()
	}
	written := 0
	for len(p) > 0 {
		chunk := min(len(p), 64<<10)
		n, err := t.w.Write(p[:chunk])
		written += n
		t.sent += int64(n)
		if err != nil {
			return written, err
		}
		p = p[chunk:]
		due := time.Duration(float64(t.sent) / t.bw * float64(time.Second))
		if d := due - time.Since(t.start); d > 0 {
			time.Sleep(d)
		}
	}
	return written, nil
}

func datasetSize(dir string) int64 {
	var n int64
	filepath.Walk(dir, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			n += fi.Size()
		}
		return nil
	})
	return n
}

func TestXferBench(t *testing.T) {
	if *dataDir == "" {
		t.Skip("pass -args -data DIR")
	}
	sets, err := os.ReadDir(*dataDir)
	if err != nil {
		t.Fatal(err)
	}
	var bws []float64
	for _, s := range strings.Split(*bwList, ",") {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err == nil {
			bws = append(bws, v*1e6)
		}
	}
	want := map[string]bool{}
	for _, v := range strings.Split(*only, ",") {
		if v != "" {
			want[v] = true
		}
	}
	work := t.TempDir()
	ctx := context.Background()

	fmt.Printf("GOMAXPROCS=%d\n", runtime.GOMAXPROCS(0))
	fmt.Printf("%-8s %-14s %8s %7s %9s %9s %9s", "data", "variant", "MB", "ratio", "packCPU", "packWall", "unpkCPU")
	for _, bw := range bws {
		fmt.Printf(" %8s", fmt.Sprintf("@%.0fMB/s", bw/1e6))
	}
	fmt.Println()

	for _, s := range sets {
		if !s.IsDir() {
			continue
		}
		src := filepath.Join(*dataDir, s.Name())
		entries, _ := os.ReadDir(src)
		var paths []string
		for _, e := range entries {
			paths = append(paths, filepath.Join(src, e.Name()))
		}
		raw := datasetSize(src)

		for _, v := range benchVariants() {
			if len(want) > 0 && !want[v.name] {
				continue
			}
			// 1. Pack to a file: sender CPU and wire size.
			blob := filepath.Join(work, "blob")
			f, _ := os.Create(blob)
			cw := &countWriter{}
			runtime.GC()
			c0, w0 := cpuTime(), time.Now()
			enc, err := v.pack(ctx, io.MultiWriter(f, cw), paths)
			packWall := time.Since(w0)
			packCPU := cpuTime() - c0
			f.Close()
			if err != nil {
				t.Fatalf("%s/%s pack: %v", s.Name(), v.name, err)
			}

			// 2. Unpack from the file: receiver CPU.
			out := filepath.Join(work, "out")
			os.RemoveAll(out)
			rf, _ := os.Open(blob)
			runtime.GC()
			c0 = cpuTime()
			if err := benchUnpack(ctx, rf, enc, out); err != nil {
				t.Fatalf("%s/%s unpack: %v", s.Name(), v.name, err)
			}
			unpackCPU := cpuTime() - c0
			rf.Close()
			os.RemoveAll(out)

			fmt.Printf("%-8s %-14s %8.0f %7.2f %9s %9s %9s", s.Name(), v.name, float64(cw.n)/1e6,
				float64(raw)/float64(max(cw.n, 1)), round(packCPU), round(packWall), round(unpackCPU))

			// 3. End to end through a throttled link, all stages overlapping.
			for _, bw := range bws {
				os.RemoveAll(out)
				pr, pw := io.Pipe()
				w0 := time.Now()
				go func() {
					_, err := v.pack(ctx, &throttled{w: pw, bw: bw}, paths)
					pw.CloseWithError(err)
				}()
				if err := benchUnpack(ctx, pr, enc, out); err != nil {
					t.Fatalf("%s/%s e2e: %v", s.Name(), v.name, err)
				}
				fmt.Printf(" %8s", round(time.Since(w0)))
			}
			os.RemoveAll(out)
			fmt.Println()
		}
	}
}

func round(d time.Duration) string { return d.Round(10 * time.Millisecond).String() }
