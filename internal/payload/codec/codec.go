// Package codec is the zstd form of stored payloads. It has no dependencies, so the
// payload store, the database layer and the API can all use it.
package codec

import (
	"bytes"
	"errors"
	"fmt"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// Compressed payloads.
//
// A stored payload is one of three forms:
//
//	raw JSON                         - the payload itself (never starts with 0x00)
//	"\x00sutra-ref:" + object name    - the payload is in GCS (see package payload)
//	"\x00sutra-zst:" + zstd frame     - the payload, compressed with zstd
//
// The zstd form is used inline in Postgres and as the body of GCS payload objects.
// Both prefixes are 11 bytes and start with 0x00, so JSON can never be mistaken for
// either, and SQL that looks for references (substring(col FOR 11)) never matches a
// compressed value. Every server can read the zstd form; writing it is switched on
// with SUTRA_PAYLOAD_COMPRESSION=zstd (see docs/concepts/payloads-and-gcs.md).

var zstdPrefix = []byte("\x00sutra-zst:")

// refPrefix marks a GCS reference (owned by package payload; repeated here so the
// codec never compresses one).
var refPrefix = []byte("\x00sutra-ref:")

func isRef(b []byte) bool { return bytes.HasPrefix(b, refPrefix) }

// Compression modes (SUTRA_PAYLOAD_COMPRESSION).
const (
	CompressionOff  = "off"
	CompressionZstd = "zstd"
)

// CompressMin is the smallest payload worth compressing. Below it the zstd frame
// header and prefix (about 20 bytes) eat most of the gain.
const CompressMin = 256

// DefaultDecodeLimit bounds decoded bytes when no explicit limit is set.
const DefaultDecodeLimit = 256 << 20

// IsCompressed reports whether b is a zstd-compressed payload.
func IsCompressed(b []byte) bool { return bytes.HasPrefix(b, zstdPrefix) }

var (
	codecOnce sync.Once
	encoder   *zstd.Encoder
	decoder   *zstd.Decoder
	codecErr  error
)

// The encoder and decoder are safe for concurrent EncodeAll/DecodeAll calls.
func codec() (*zstd.Encoder, *zstd.Decoder, error) {
	codecOnce.Do(func() {
		// Fastest level: measured on JSON payloads it stores the same size as the
		// default level (16-19% of the original) at about 2/3 of the CPU.
		encoder, codecErr = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest),
			zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(4<<20), zstd.WithZeroFrames(true))
		if codecErr != nil {
			return
		}
		// Decompress validates the size before allocation. Limit output to that
		// exact buffer even if the input contains additional frames.
		decoder, codecErr = zstd.NewReader(nil, zstd.WithDecoderConcurrency(0),
			zstd.WithDecoderMaxWindow(8<<20), zstd.WithDecodeAllCapLimit(true), zstd.WithDecoderMaxMemory(1<<63))
	})
	return encoder, decoder, codecErr
}

// Compress returns the zstd form of data when it is at least CompressMin bytes and
// the result is smaller; otherwise data unchanged. References and already
// compressed values are returned unchanged.
func Compress(data []byte) []byte {
	if len(data) < CompressMin || isRef(data) || IsCompressed(data) {
		return data
	}
	enc, _, err := codec()
	if err != nil {
		return data // cannot happen with static options; storing raw is always correct
	}
	out := make([]byte, len(zstdPrefix), len(zstdPrefix)+len(data)/2)
	copy(out, zstdPrefix)
	out = enc.EncodeAll(data, out)
	if len(out) >= len(data) {
		return data // incompressible (files, random data): keep the original
	}
	return out
}

// RawSize is the payload's own size for a stored value: the decoded size of the zstd
// form (read from its frame header, nothing is decoded), else len(b). Used for the
// sizes reported in history events, so they do not depend on compression.
func RawSize(b []byte) int {
	if !IsCompressed(b) {
		return len(b)
	}
	var hdr zstd.Header
	if hdr.Decode(b[len(zstdPrefix):]) != nil || !hdr.HasFCS {
		return len(b)
	}
	return int(hdr.FrameContentSize)
}

// ErrCorrupt is returned for a compressed payload that cannot be decoded.
var ErrCorrupt = errors.New("compressed payload is corrupt")

// Decompress returns the payload for a stored value: the decoded bytes for the zstd
// form, b unchanged for anything else (raw JSON or a reference). A decoded size over
// limit (> 0) is refused, so a damaged or hostile value cannot use unbounded memory.
func Decompress(b []byte, limit int) ([]byte, error) {
	if !IsCompressed(b) {
		return b, nil
	}
	_, dec, err := codec()
	if err != nil {
		return nil, err
	}
	frame := b[len(zstdPrefix):]
	var hdr zstd.Header
	if err := hdr.Decode(frame); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if !hdr.HasFCS {
		return nil, fmt.Errorf("%w: no content size", ErrCorrupt)
	}
	if limit <= 0 {
		limit = DefaultDecodeLimit
	}
	if hdr.FrameContentSize > uint64(limit) {
		return nil, fmt.Errorf("%w: decoded size %d is over the limit %d", ErrCorrupt, hdr.FrameContentSize, limit)
	}
	out, err := dec.DecodeAll(frame, make([]byte, 0, int(hdr.FrameContentSize)))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if uint64(len(out)) != hdr.FrameContentSize {
		return nil, fmt.Errorf("%w: decoded %d bytes, header says %d", ErrCorrupt, len(out), hdr.FrameContentSize)
	}
	return out, nil
}
