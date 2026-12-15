package payload

import "github.com/debrajrout/sutra/internal/payload/codec"

// The zstd form of stored payloads lives in package codec (no dependencies, so the
// database layer can use it too). These names keep callers short.
const (
	CompressionOff  = codec.CompressionOff
	CompressionZstd = codec.CompressionZstd
)

var (
	Compress     = codec.Compress
	Decompress   = codec.Decompress
	IsCompressed = codec.IsCompressed
	RawSize      = codec.RawSize
	ErrCorrupt   = codec.ErrCorrupt
)
