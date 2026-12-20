//go:build xferbench

package httpapi_test

// Relay benchmark: one sharer, one receiver, both on links of -bw MB/s,
// through the host. "stored" waits for the upload to finish before
// downloading (the first design); "live" starts the download at once.
//
//	go test -tags xferbench -run TestRelayBench -v ./internal/httpapi -args -data DIR

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/model"
	"github.com/Rc121122/GoTeamWork/internal/transfer"
)

var (
	relayData = flag.String("data", "", "folder of datasets")
	relayBW   = flag.Float64("bw", 25, "link speed of each side, MB/s")
)

type slowReader struct {
	r     io.Reader
	bw    float64
	start time.Time
	n     int64
}

func (s *slowReader) Read(p []byte) (int, error) {
	if s.start.IsZero() {
		s.start = time.Now()
	}
	n, err := s.r.Read(p[:min(len(p), 64<<10)])
	s.n += int64(n)
	if d := time.Duration(float64(s.n)/s.bw*float64(time.Second)) - time.Since(s.start); d > 0 {
		time.Sleep(d)
	}
	return n, err
}

func TestRelayBench(t *testing.T) {
	if *relayData == "" {
		t.Skip("pass -args -data DIR")
	}
	sets, _ := os.ReadDir(*relayData)
	bw := *relayBW * 1e6
	fmt.Printf("%-8s %10s %10s\n", "data", "stored", "live")
	for _, s := range sets {
		src := filepath.Join(*relayData, s.Name())
		ents, _ := os.ReadDir(src)
		var paths []string
		for _, e := range ents {
			paths = append(paths, filepath.Join(src, e.Name()))
		}
		fmt.Printf("%-8s", s.Name())
		for _, live := range []bool{false, true} {
			fmt.Printf(" %10s", relayOnce(t, paths, bw, live).Round(10*time.Millisecond))
		}
		fmt.Println()
	}
}

func relayOnce(t *testing.T, paths []string, bw float64, live bool) time.Duration {
	h := newHost(t, nil)
	ctx := context.Background()
	a, b := h.join(t, "A"), h.join(t, "B")
	room, _ := a.CreateRoom(ctx, "R")
	b.RequestJoin(ctx, room.ID)
	a.ApproveJoin(ctx, room.ID, b.user.ID)
	entries, total, err := transfer.Scan(paths)
	if err != nil {
		t.Fatal(err)
	}
	e, err := a.Post(ctx, room.ID, &model.Files{Entries: entries})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	uploaded := make(chan error, 1)
	go func() {
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(transfer.Pack(ctx, pw, paths, transfer.Frames, total, nil)) }()
		_, err := a.Upload(ctx, e.ID, transfer.Frames, &slowReader{r: pr, bw: bw})
		uploaded <- err
	}()
	if !live {
		if err := <-uploaded; err != nil {
			t.Fatal(err)
		}
	}
	dl, err := b.Download(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer dl.Close()
	dest := t.TempDir()
	if _, err := transfer.Unpack(ctx, &slowReader{r: dl, bw: bw}, dl.Encoding, dest, 0, nil); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	if live {
		if err := <-uploaded; err != nil {
			t.Fatal(err)
		}
	}
	os.RemoveAll(dest)
	return took
}
