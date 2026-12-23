//go:build xferbench

package transfer

import (
	"context"
	"io"

	"github.com/Rc121122/GoTeamWork/internal/archive"
	"github.com/klauspost/compress/zstd"
)

func zstdVariant(name string, opts ...zstd.EOption) variant {
	return variant{name, func(ctx context.Context, w io.Writer, paths []string) (string, error) {
		enc, err := zstd.NewWriter(w, opts...)
		if err != nil {
			return "", err
		}
		if err := archive.TarPaths(paths, enc); err != nil {
			enc.Close()
			return "", err
		}
		return "zstd-stream", enc.Close()
	}}
}

func framesVariant(name string, opt FrameOptions) variant {
	return variant{name, func(ctx context.Context, w io.Writer, paths []string) (string, error) {
		return Frames, PackWith(ctx, w, paths, Frames, 0, nil, opt)
	}}
}

func benchVariants() []variant {
	return []variant{
		framesVariant("frames", FrameOptions{}),                  // what the app sends
		framesVariant("frames-fast", FrameOptions{MaxLevel: -1}), // never raises the level
		framesVariant("frames-4m", FrameOptions{ChunkSize: 4 << 20}),
		{"identity", func(ctx context.Context, w io.Writer, paths []string) (string, error) {
			return Identity, Pack(ctx, w, paths, Identity, 0, nil)
		}},
		zstdVariant("zstd1-stream", zstd.WithEncoderLevel(zstd.SpeedFastest)), // the first design
	}
}

// benchUnpack is Unpack plus the single-stream zstd format of the first
// design, kept here for comparison.
func benchUnpack(ctx context.Context, r io.Reader, enc, dest string) error {
	if enc != "zstd-stream" {
		_, err := Unpack(ctx, r, enc, dest, 0, nil)
		return err
	}
	dec, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(0))
	if err != nil {
		return err
	}
	defer dec.Close()
	_, err = archive.ExtractTar(dec, dest)
	return err
}
