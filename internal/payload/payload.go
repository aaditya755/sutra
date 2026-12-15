// Package payload keeps big payloads out of Postgres. A payload larger than the
// inline limit is uploaded to GCS and the database stores a short reference
// instead: the bytes "\x00sutra-ref:" followed by the object name. JSON never
// starts with a 0x00 byte, so a reference can never be confused with real data.
//
// Upload happens before the database transaction. If the transaction then fails,
// the object is left behind; cleanup must account for live references and restorable backups.
package payload

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/debrajrout/sutra/internal/safego"

	"cloud.google.com/go/storage"
	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/payload/codec"
)

var refPrefix = []byte("\x00sutra-ref:")

// Store decides where each payload lives.
type Store struct {
	InlineMax int    // payloads up to this size stay in Postgres
	Max       int    // hard limit for any payload
	Bucket    string // empty: no GCS, everything stays inline (dev only)
	// Compress: write payloads in the zstd form (codec.go), inline and as GCS object
	// bodies. Reading the zstd form works whether or not this is set.
	Compress bool
	client   *storage.Client

	// upload and download are the GCS calls (tests replace them to inject failures).
	upload   func(ctx context.Context, name string, data []byte) error
	download func(ctx context.Context, name string) ([]byte, error)
}

// ErrTooLarge is returned for payloads over Max.
var ErrTooLarge = errors.New("payload is larger than the limit")

func New(ctx context.Context, bucket string, inlineMax, maxSize int) (*Store, error) {
	s := &Store{InlineMax: inlineMax, Max: maxSize, Bucket: bucket}
	if bucket == "" {
		return s, nil
	}
	c, err := storage.NewClient(ctx, storage.WithJSONReads()) // uses Workload Identity / ADC; STORAGE_EMULATOR_HOST for tests
	if err != nil {
		return nil, fmt.Errorf("gcs client: %w", err)
	}
	s.client = c
	return s, nil
}

// uploadObject writes one payload object (the test hook if set).
func (s *Store) uploadObject(ctx context.Context, name string, data []byte) error {
	started := time.Now()
	var err error
	if s.upload != nil {
		err = s.upload(ctx, name, data)
	} else {
		w := s.client.Bucket(s.Bucket).Object(name).NewWriter(ctx)
		w.ContentType = "application/json"
		if IsCompressed(data) {
			w.ContentType = "application/x-sutra-zstd" // "\x00sutra-zst:" + zstd frame, see codec.go
		}
		w.ChunkSize = 0 // one request for small objects
		if _, err = w.Write(data); err != nil {
			w.Close()
		} else {
			err = w.Close()
		}
	}
	switch {
	case err == nil:
		metrics.PayloadUploads.WithLabelValues("ok").Inc()
		metrics.PayloadUploadDuration.Observe(time.Since(started).Seconds())
	case ctx.Err() != nil:
		metrics.PayloadUploads.WithLabelValues("canceled").Inc()
	default:
		metrics.PayloadUploads.WithLabelValues("error").Inc()
	}
	if err != nil {
		return fmt.Errorf("upload payload: %w", err)
	}
	return nil
}

func (s *Store) downloadObject(ctx context.Context, name string) ([]byte, error) {
	var b []byte
	var err error
	if s.download != nil {
		b, err = s.download(ctx, name)
	} else {
		var r *storage.Reader
		if r, err = s.client.Bucket(s.Bucket).Object(name).NewReader(ctx); err == nil {
			b, err = io.ReadAll(r)
			r.Close()
		}
	}
	if err != nil {
		metrics.PayloadDownloads.WithLabelValues("error").Inc()
		return nil, fmt.Errorf("download payload %s: %w", name, err)
	}
	metrics.PayloadDownloads.WithLabelValues("ok").Inc()
	return b, nil
}

// newName is the object name of a new payload: payloads/<ns>/<UTC date>/<uuid>, the
// only form the cleanup job (internal/payloadgc) will ever delete.
func newName(ns string) string {
	return fmt.Sprintf("payloads/%s/%s/%s", ns, time.Now().UTC().Format("2006-01-02"), uuid.NewString())
}

// MakeRef is what Postgres stores for a payload kept in object name.
func MakeRef(name string) []byte { return append(append([]byte{}, refPrefix...), name...) }

// encode is the form a payload is written in: zstd when compression is on and it
// helps (Compress keeps small, incompressible and already encoded values as they are).
func (s *Store) encode(data []byte) []byte {
	if s == nil || !s.Compress || (s.Max <= 0 && len(data) > codec.DefaultDecodeLimit) {
		return data
	}
	return Compress(data)
}

// decode turns a downloaded object body or inline value into the payload.
func (s *Store) decode(b []byte) ([]byte, error) {
	limit := 0
	if s != nil && s.Max > 0 {
		limit = s.Max
	}
	return Decompress(b, limit)
}

// DefaultConcurrency is how many uploads or downloads one batch runs at once when
// the caller passes 0 (SUTRA_PAYLOAD_CONCURRENCY).
const DefaultConcurrency = 16

// NeedsUpload reports whether an inline payload will be sent to GCS by PutAll.
func (s *Store) NeedsUpload(data []byte) bool {
	return s.HasBucket() && len(data) > s.InlineMax && !IsRef(data)
}

// PutAll is Put for many payloads at once, with at most conc uploads running. Each
// *items[i] is replaced by what to store in Postgres. All or nothing: the first
// error cancels the uploads still running, starts no new ones, waits for every
// started upload to end and returns that error; the caller then writes nothing, so
// no reference to any object of the batch is saved. Objects that were uploaded stay
// unreferenced and the payload cleanup job removes them after its grace period.
func (s *Store) PutAll(ctx context.Context, ns string, items []*[]byte, conc int) error {
	if s == nil {
		return nil
	}
	var big []int
	for i, it := range items {
		if it == nil || len(*it) == 0 || IsRef(*it) {
			continue
		}
		if s.Max > 0 && len(*it) > s.Max {
			return ErrTooLarge
		}
		if s.NeedsUpload(*it) {
			big = append(big, i)
		}
	}
	out := make([][]byte, len(items))
	err := s.forEach(ctx, len(big), conc, func(ctx context.Context, k int) error {
		i := big[k]
		name := newName(ns)
		if err := s.uploadObject(ctx, name, s.encode(*items[i])); err != nil {
			return err
		}
		out[i] = MakeRef(name)
		return nil
	})
	if err != nil {
		return err
	}
	for _, i := range big {
		*items[i] = out[i]
	}
	// Inline values are encoded only after every upload succeeded (all or nothing).
	if s.Compress {
		for _, it := range items {
			if it != nil && len(*it) > 0 {
				*it = s.encode(*it)
			}
		}
	}
	return nil
}

// GetAll is Get for many stored payloads at once (at most conc downloads running).
// Each *items[i] that is a reference is replaced by the payload. On error nothing is replaced.
func (s *Store) GetAll(ctx context.Context, items []*[]byte, conc int) error {
	var refs []int
	decoded := make([][]byte, len(items))
	for i, it := range items {
		if it == nil {
			continue
		}
		if IsRef(*it) {
			refs = append(refs, i)
		} else if IsCompressed(*it) {
			b, err := s.decode(*it)
			if err != nil {
				return err
			}
			decoded[i] = b
		}
	}
	if len(refs) == 0 {
		for i, b := range decoded {
			if b != nil {
				*items[i] = b
			}
		}
		return nil
	}
	if !s.HasBucket() && (s == nil || s.download == nil) {
		return errors.New("payload is in GCS but no bucket is configured")
	}
	out := make([][]byte, len(items))
	err := s.forEach(ctx, len(refs), conc, func(ctx context.Context, k int) error {
		i := refs[k]
		b, err := s.downloadObject(ctx, string((*items[i])[len(refPrefix):]))
		if err == nil {
			b, err = s.decode(b)
		}
		out[i] = b
		return err
	})
	if err != nil {
		return err
	}
	for _, i := range refs {
		*items[i] = out[i]
	}
	for i, b := range decoded {
		if b != nil {
			*items[i] = b
		}
	}
	return nil
}

// Stage uploads payloads that a workflow task will reference when it completes
// (big fan-outs). It returns one object name per payload, "" for payloads small enough
// to stay inline (the worker sends those as they are). All or nothing, like PutAll.
func (s *Store) Stage(ctx context.Context, ns string, data [][]byte, conc int) ([]string, error) {
	names := make([]string, len(data))
	ptrs := make([]*[]byte, len(data))
	for i := range data {
		d := data[i]
		ptrs[i] = &d
	}
	if err := s.PutAll(ctx, ns, ptrs, conc); err != nil {
		return nil, err
	}
	for i, p := range ptrs {
		if name, ok := RefObject(*p); ok {
			names[i] = name
		}
	}
	return names, nil
}

// StagedRefOK reports whether a worker may use name as a staged reference in ns:
// exactly the form Put writes, in this namespace's folder, written today or
// yesterday (UTC). The date rule means a staged reference can never point at an
// object old enough for the cleanup job to delete (its grace is days).
func StagedRefOK(ns, name string, now time.Time) bool {
	if !IsPayloadName(name) {
		return false
	}
	rest, ok := strings.CutPrefix(name, PayloadPrefix+ns+"/")
	if !ok || strings.Count(rest, "/") != 1 {
		return false
	}
	date := rest[:strings.IndexByte(rest, '/')]
	now = now.UTC()
	return date == now.Format("2006-01-02") || date == now.Add(-24*time.Hour).Format("2006-01-02")
}

// forEach runs fn(0..n-1) with at most conc at once. The first error cancels ctx for
// the running calls, no new call starts, and forEach returns after all have ended.
func (s *Store) forEach(ctx context.Context, n, conc int, fn func(ctx context.Context, i int) error) error {
	if conc <= 0 {
		conc = DefaultConcurrency
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup
	var once sync.Once
	var first error
	for i := 0; i < n; i++ {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		safego.Go("payload transfer", func() {
			defer func() { <-sem; wg.Done() }()
			var err error
			if pe := safego.Run("payload transfer", func() { err = fn(ctx, i) }); pe != nil {
				err = pe // a panic fails the batch like any error
			}
			if err != nil {
				once.Do(func() { first = err; cancel(err) })
			}
		})
	}
	wg.Wait()
	if first != nil {
		return first
	}
	return context.Cause(ctx) // the caller's ctx ended before all were started
}

// IsRef reports whether b is a reference to an object, not the payload itself.
func IsRef(b []byte) bool { return bytes.HasPrefix(b, refPrefix) }

// Put returns what to store in Postgres for data: data itself, or a reference after uploading it.
func (s *Store) Put(ctx context.Context, ns string, data []byte) ([]byte, error) {
	if s == nil || len(data) <= s.InlineMax || !s.HasBucket() {
		if s != nil && s.Max > 0 && len(data) > s.Max {
			return nil, ErrTooLarge
		}
		return s.encode(data), nil
	}
	if s.Max > 0 && len(data) > s.Max {
		return nil, ErrTooLarge
	}
	name := newName(ns)
	if err := s.uploadObject(ctx, name, s.encode(data)); err != nil {
		return nil, err
	}
	return MakeRef(name), nil
}

// Get turns what was stored back into the payload (downloading it if it is a reference).
func (s *Store) Get(ctx context.Context, stored []byte) ([]byte, error) {
	if !IsRef(stored) {
		return s.decode(stored)
	}
	if s == nil || (s.client == nil && s.download == nil) {
		return nil, errors.New("payload is in GCS but no bucket is configured")
	}
	b, err := s.downloadObject(ctx, string(stored[len(refPrefix):]))
	if err != nil {
		return nil, err
	}
	return s.decode(b)
}

// HasBucket reports whether a GCS bucket is configured.
func (s *Store) HasBucket() bool { return s != nil && (s.client != nil || s.upload != nil) }

// OpenObject opens an archive object by its full bucket path.
func (s *Store) OpenObject(ctx context.Context, name string) (io.ReadCloser, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("no bucket configured")
	}
	return s.client.Bucket(s.Bucket).Object(name).NewReader(ctx)
}

// PutObject writes an object as is (used by the archiver).
func (s *Store) PutObject(ctx context.Context, name, contentType string, data []byte) error {
	if s == nil || s.client == nil {
		return errors.New("no bucket configured")
	}
	w := s.client.Bucket(s.Bucket).Object(name).NewWriter(ctx)
	w.ContentType = contentType
	if _, err := w.Write(data); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

func (s *Store) Close() error {
	if s == nil || s.client == nil {
		return nil
	}
	return s.client.Close()
}
