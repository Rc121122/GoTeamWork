package transfer

// The "frames" encoding: the tar stream is cut into chunks of up to
// ChunkSize bytes, and each chunk travels as its own frame, either
// compressed with zstd or raw.
//
// Why not one zstd stream (the first design):
//
//   - Several cores. A single zstd stream is compressed by one core; chunks
//     are independent, so every core can work on its own chunk, on both the
//     sending and the receiving side.
//   - Mixed folders. A project folder with a 300 MB video in it used to be
//     compressed end to end, burning CPU on the video for nothing. Here each
//     chunk decides: the packer tells the writer which file types are
//     already compressed, and a 32 KB trial compression catches the rest
//     (encrypted files, unknown formats), so incompressible data goes raw.
//   - Adaptive level. When the network is the bottleneck, finished chunks
//     pile up waiting to be sent, and the spare CPU time is spent on a
//     stronger level, which puts fewer bytes on the wire. When the CPU is
//     the bottleneck the level drops back to the fastest. This is the idea
//     behind `zstd --adapt`.
//
// Wire format, all integers big-endian:
//
//	frame   = kind:uint8 rawLen:uint32 [payloadLen:uint32 payload]
//	kind    = 0 raw (payload is rawLen bytes, no payloadLen field)
//	        | 1 zstd (payload decompresses to exactly rawLen bytes)
//	        | 0xFF end (rawLen is 0; nothing follows)
//
// The end frame lets the receiver tell a finished stream from one that was
// cut off, which a plain tar stream cannot always do.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// Frames is the encoding name for this format.
const Frames = "frames"

// ChunkSize is the default chunk size. Small enough that a 100 MB folder
// still gives every core work, large enough that each zstd call sees enough
// data to compress well.
const ChunkSize = 1 << 20

// MaxChunkSize is the largest chunk a reader accepts, which bounds the
// memory a hostile stream can make the receiver use.
const MaxChunkSize = 8 << 20

const (
	kindRaw  = 0
	kindZstd = 1
	kindEnd  = 0xFF

	// A chunk is cut early where incompressible data starts or stops, but
	// not if that would leave a chunk smaller than this.
	minSplit = 64 << 10

	// Size of the trial compression that decides whether a chunk is worth
	// compressing, and the ratio it must reach.
	probeSize  = 32 << 10
	probeRatio = 0.97
)

// The levels the adaptive controller moves between, cheapest first.
var levels = []zstd.EncoderLevel{zstd.SpeedFastest, zstd.SpeedDefault, zstd.SpeedBetterCompression}

// FrameStats describes what a FrameWriter did, for tests and benchmarks.
type FrameStats struct {
	Chunks, RawChunks int
	ByLevel           [3]int // compressed chunks per entry of levels
	RawBytes, Wire    int64
}

type frameJob struct {
	seq          int
	data         []byte // the chunk; sent as is for raw frames
	compressible bool
	level        int
	hdr          []byte // frame header
	body         []byte // frame payload: data, or a pooled compressed buffer
	done         chan struct{}
}

// FrameWriter compresses what is written to it into frames on w, using up
// to Workers goroutines. Call Hint before writing each file's content and
// Close at the end.
type FrameWriter struct {
	w        io.Writer
	maxLevel int
	chunk    int

	cur      []byte
	curHint  bool // compressibility of the bytes in cur
	hasHint  bool
	nextHint bool

	jobs    chan *frameJob
	pending chan *frameJob // in order, for the sender
	wg      sync.WaitGroup
	sendErr chan error
	encs    [3]*zstd.Encoder
	seq     int
	closed  bool

	mu      sync.Mutex
	level   int
	backlog int // chunks finished but not yet sent
	stats   FrameStats
	err     error
}

// FrameOptions tunes a FrameWriter. The zero value is the app's default.
type FrameOptions struct {
	Workers   int // default GOMAXPROCS
	MaxLevel  int // highest index into levels the controller may use; default 1 (zstd's default level)
	ChunkSize int // default ChunkSize, at most MaxChunkSize
}

// Chunk and compressed buffers are reused: a transfer moves gigabytes in
// 1 MiB pieces, and fresh allocations would keep the garbage collector busy.
var (
	bufPool  = sync.Pool{New: func() any { b := make([]byte, 0, ChunkSize); return &b }}
	compPool = sync.Pool{New: func() any { b := make([]byte, 0, ChunkSize/2); return &b }}
)

func putBuf(pool *sync.Pool, b []byte) {
	b = b[:0]
	pool.Put(&b)
}

// NewFrameWriter starts the workers. Close must be called.
func NewFrameWriter(w io.Writer, opt FrameOptions) (*FrameWriter, error) {
	n := opt.Workers
	if n <= 0 {
		n = runtime.GOMAXPROCS(0)
	}
	maxLevel := opt.MaxLevel
	if maxLevel == 0 {
		maxLevel = 1
	}
	maxLevel = min(max(maxLevel, 0), len(levels)-1)
	chunk := opt.ChunkSize
	if chunk <= 0 {
		chunk = ChunkSize
	}
	chunk = min(max(chunk, 4*probeSize), MaxChunkSize)
	fw := &FrameWriter{
		w:        w,
		maxLevel: maxLevel,
		chunk:    chunk,
		jobs:     make(chan *frameJob, n),
		pending:  make(chan *frameJob, 2*n),
		sendErr:  make(chan error, 1),
		nextHint: true,
	}
	for i := 0; i <= maxLevel; i++ {
		enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(levels[i]), zstd.WithEncoderConcurrency(n),
			zstd.WithEncoderCRC(true), zstd.WithLowerEncoderMem(true))
		if err != nil {
			return nil, err
		}
		fw.encs[i] = enc
	}
	fw.wg.Add(n)
	for range n {
		go fw.worker()
	}
	go fw.sender()
	return fw, nil
}

// Hint says whether the bytes written next are worth compressing.
func (fw *FrameWriter) Hint(compressible bool) {
	fw.nextHint = compressible
}

// Write buffers p into chunks and queues full chunks for compression.
func (fw *FrameWriter) Write(p []byte) (int, error) {
	if err := fw.failed(); err != nil {
		return 0, err
	}
	written := 0
	for len(p) > 0 {
		if fw.cur == nil {
			fw.cur = (*bufPool.Get().(*[]byte))[:0]
			fw.hasHint = false
		}
		// Start a new chunk where compressible and incompressible data meet,
		// so a video's chunks go raw while the code around it is compressed.
		if fw.hasHint && fw.nextHint != fw.curHint && len(fw.cur) >= minSplit {
			if err := fw.flush(); err != nil {
				return written, err
			}
			continue
		}
		// A chunk is worth compressing if any part of it is.
		if !fw.hasHint {
			fw.curHint, fw.hasHint = fw.nextHint, true
		} else if fw.nextHint {
			fw.curHint = true
		}
		n := min(len(p), fw.chunk-len(fw.cur))
		fw.cur = append(fw.cur, p[:n]...)
		p = p[n:]
		written += n
		if len(fw.cur) == fw.chunk {
			if err := fw.flush(); err != nil {
				return written, err
			}
		}
	}
	return written, nil
}

func (fw *FrameWriter) flush() error {
	if len(fw.cur) == 0 {
		return nil
	}
	fw.mu.Lock()
	level := fw.level
	fw.mu.Unlock()
	job := &frameJob{seq: fw.seq, data: fw.cur, compressible: fw.curHint, level: level, done: make(chan struct{})}
	fw.seq++
	fw.cur = nil
	// pending first, so the sender sees jobs in order; it blocks when too
	// many chunks are in flight, which is the backpressure.
	select {
	case fw.pending <- job:
	case err := <-fw.sendErr:
		fw.setErr(err)
		return err
	}
	fw.jobs <- job
	return nil
}

func (fw *FrameWriter) worker() {
	defer fw.wg.Done()
	for job := range fw.jobs {
		fw.encode(job)
		close(job.done)
	}
}

// encode decides how a chunk travels and fills in the frame.
func (fw *FrameWriter) encode(job *frameJob) {
	raw := job.data
	if job.compressible {
		worth := true
		if len(raw) > 2*probeSize {
			probe := fw.encs[0].EncodeAll(raw[:probeSize], (*compPool.Get().(*[]byte))[:0])
			worth = float64(len(probe)) < probeRatio*probeSize
			putBuf(&compPool, probe)
		}
		if worth {
			out := fw.encs[job.level].EncodeAll(raw, (*compPool.Get().(*[]byte))[:0])
			if float64(len(out)) < probeRatio*float64(len(raw)) {
				hdr := make([]byte, 9)
				hdr[0] = kindZstd
				binary.BigEndian.PutUint32(hdr[1:5], uint32(len(raw)))
				binary.BigEndian.PutUint32(hdr[5:9], uint32(len(out)))
				job.hdr, job.body = hdr, out
				fw.count(job, true, int64(9+len(out)))
				putBuf(&bufPool, raw)
				job.data = nil
				return
			}
			putBuf(&compPool, out)
		}
	}
	hdr := make([]byte, 5)
	hdr[0] = kindRaw
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(raw)))
	job.hdr, job.body = hdr, raw // the sender returns raw to the pool
	fw.count(job, false, int64(5+len(raw)))
}

func (fw *FrameWriter) count(job *frameJob, compressed bool, wire int64) {
	fw.mu.Lock()
	defer fw.mu.Unlock()
	fw.stats.Chunks++
	fw.stats.RawBytes += int64(len(job.data))
	fw.stats.Wire += wire
	if compressed {
		fw.stats.ByLevel[job.level]++
	} else {
		fw.stats.RawChunks++
	}
}

// sender writes finished frames in order and steers the level: if the next
// frame is ready before the network has taken the previous one, the network
// is the bottleneck and there is CPU to spare.
func (fw *FrameWriter) sender() {
	var err error
	ready, starved := 0, 0
	for job := range fw.pending {
		select {
		case <-job.done:
			ready++
		default:
			starved++
			<-job.done
		}
		if err == nil {
			if _, err = fw.w.Write(job.hdr); err == nil {
				_, err = fw.w.Write(job.body)
			}
			if err != nil {
				fw.sendErr <- err
			}
		}
		if job.data != nil {
			putBuf(&bufPool, job.data)
		} else {
			putBuf(&compPool, job.body)
		}
		job.data, job.body = nil, nil
		// Decide every 8 chunks. Mostly ready: the wire is slower than the
		// compressors, so compress harder. Often starved: back off.
		if ready+starved == 8 {
			fw.mu.Lock()
			switch {
			case ready >= 7 && len(fw.pending) >= cap(fw.pending)/2 && fw.level < fw.maxLevel:
				fw.level++
			case starved >= 3 && fw.level > 0:
				fw.level--
			}
			fw.mu.Unlock()
			ready, starved = 0, 0
		}
	}
	if err == nil {
		_, err = fw.w.Write([]byte{kindEnd, 0, 0, 0, 0})
		if err != nil {
			fw.sendErr <- err
		}
	}
	close(fw.sendErr)
}

func (fw *FrameWriter) setErr(err error) {
	fw.mu.Lock()
	if fw.err == nil {
		fw.err = err
	}
	fw.mu.Unlock()
}

func (fw *FrameWriter) failed() error {
	fw.mu.Lock()
	defer fw.mu.Unlock()
	return fw.err
}

// Close sends the last chunk and the end frame, and waits for the sender.
func (fw *FrameWriter) Close() error {
	if fw.closed {
		return fw.failed()
	}
	fw.closed = true
	flushErr := fw.flush()
	close(fw.pending)
	close(fw.jobs)
	fw.wg.Wait()
	for _, e := range fw.encs {
		if e != nil {
			e.Close()
		}
	}
	for err := range fw.sendErr {
		fw.setErr(err)
	}
	if flushErr != nil {
		fw.setErr(flushErr)
	}
	return fw.failed()
}

// Stats reports what was sent. Call after Close.
func (fw *FrameWriter) Stats() FrameStats {
	fw.mu.Lock()
	defer fw.mu.Unlock()
	return fw.stats
}

// ErrBadFrame means the stream is not a valid frames stream.
var ErrBadFrame = errors.New("transfer: corrupt or truncated stream")

type readJob struct {
	kind    byte
	rawLen  int
	payload []byte
	out     []byte
	err     error
	done    chan struct{}
}

// FrameReader decodes a frames stream, decompressing chunks on several
// cores while keeping their order.
type FrameReader struct {
	r       io.Reader
	dec     *zstd.Decoder
	queue   chan *readJob
	cur     []byte
	held    []byte // pooled buffer behind cur
	err     error
	stop    chan struct{}
	stopped sync.Once
}

// NewFrameReader starts decoding r. Close releases the workers.
func NewFrameReader(r io.Reader, workers int) (*FrameReader, error) {
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(workers),
		zstd.WithDecoderMaxMemory(MaxChunkSize), zstd.WithDecoderMaxWindow(MaxChunkSize))
	if err != nil {
		return nil, err
	}
	fr := &FrameReader{r: r, dec: dec, queue: make(chan *readJob, 2*workers), stop: make(chan struct{})}
	go fr.reader(workers)
	return fr, nil
}

// reader parses frames and starts their decompression; Read collects them
// in order from queue.
func (fr *FrameReader) reader(workers int) {
	sem := make(chan struct{}, workers)
	defer func() {
		// Wait for running decompressions before freeing the decoder.
		for range workers {
			sem <- struct{}{}
		}
		fr.dec.Close()
		close(fr.queue)
	}()
	var hdr [5]byte
	for {
		job := &readJob{done: make(chan struct{})}
		if _, err := io.ReadFull(fr.r, hdr[:]); err != nil {
			job.err = fmt.Errorf("%w: %v", ErrBadFrame, err)
			close(job.done)
			fr.push(job)
			return
		}
		job.kind = hdr[0]
		job.rawLen = int(binary.BigEndian.Uint32(hdr[1:]))
		switch {
		case job.kind == kindEnd:
			job.err = io.EOF
			close(job.done)
			fr.push(job)
			return
		case job.rawLen == 0 || job.rawLen > MaxChunkSize || (job.kind != kindRaw && job.kind != kindZstd):
			job.err = ErrBadFrame
			close(job.done)
			fr.push(job)
			return
		}
		size := job.rawLen
		if job.kind == kindZstd {
			var l [4]byte
			if _, err := io.ReadFull(fr.r, l[:]); err != nil {
				job.err = ErrBadFrame
				close(job.done)
				fr.push(job)
				return
			}
			size = int(binary.BigEndian.Uint32(l[:]))
			if size == 0 || size > MaxChunkSize+MaxChunkSize/8 {
				job.err = ErrBadFrame
				close(job.done)
				fr.push(job)
				return
			}
		}
		job.payload = (*bufPool.Get().(*[]byte))[:0]
		if cap(job.payload) < size {
			job.payload = make([]byte, 0, size)
		}
		job.payload = job.payload[:size]
		if _, err := io.ReadFull(fr.r, job.payload); err != nil {
			job.err = fmt.Errorf("%w: %v", ErrBadFrame, err)
			close(job.done)
			fr.push(job)
			return
		}
		if job.kind == kindRaw {
			job.out = job.payload
			close(job.done)
		} else {
			select {
			case sem <- struct{}{}:
			case <-fr.stop:
				return
			}
			go func(j *readJob) {
				defer func() { <-sem }()
				out, err := fr.dec.DecodeAll(j.payload, (*bufPool.Get().(*[]byte))[:0])
				switch {
				case err != nil:
					j.err = fmt.Errorf("%w: %v", ErrBadFrame, err)
				case len(out) != j.rawLen:
					j.err = ErrBadFrame
				}
				putBuf(&bufPool, j.payload)
				j.out, j.payload = out, nil
				close(j.done)
			}(job)
		}
		if !fr.push(job) {
			return
		}
	}
}

func (fr *FrameReader) push(job *readJob) bool {
	select {
	case fr.queue <- job:
		return true
	case <-fr.stop:
		return false
	}
}

// Read returns the decoded tar stream.
func (fr *FrameReader) Read(p []byte) (int, error) {
	for len(fr.cur) == 0 {
		if fr.held != nil {
			putBuf(&bufPool, fr.held)
			fr.held = nil
		}
		if fr.err != nil {
			return 0, fr.err
		}
		job, ok := <-fr.queue
		if !ok {
			fr.err = ErrBadFrame
			continue
		}
		<-job.done
		if job.err != nil {
			fr.err = job.err
			continue
		}
		fr.cur, fr.held = job.out, job.out
	}
	n := copy(p, fr.cur)
	fr.cur = fr.cur[n:]
	return n, nil
}

// Close stops decoding. The background reader exits at its next frame or
// when the underlying reader fails, and then frees the decoder.
func (fr *FrameReader) Close() {
	fr.stopped.Do(func() { close(fr.stop) })
}
