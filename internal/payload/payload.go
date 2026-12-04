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
	"time"

	"cloud.google.com/go/storage"
	"github.com/google/uuid"
)

var refPrefix = []byte("\x00sutra-ref:")

// Store decides where each payload lives.
type Store struct {
	InlineMax int    // payloads up to this size stay in Postgres
	Max       int    // hard limit for any payload
	Bucket    string // empty: no GCS, everything stays inline (dev only)
	client    *storage.Client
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

// IsRef reports whether b is a reference to an object, not the payload itself.
func IsRef(b []byte) bool { return bytes.HasPrefix(b, refPrefix) }

// Put returns what to store in Postgres for data: data itself, or a reference after uploading it.
func (s *Store) Put(ctx context.Context, ns string, data []byte) ([]byte, error) {
	if s == nil || len(data) <= s.InlineMax || s.client == nil {
		if s != nil && s.Max > 0 && len(data) > s.Max {
			return nil, ErrTooLarge
		}
		return data, nil
	}
	if s.Max > 0 && len(data) > s.Max {
		return nil, ErrTooLarge
	}
	name := fmt.Sprintf("payloads/%s/%s/%s", ns, time.Now().UTC().Format("2006-01-02"), uuid.NewString())
	w := s.client.Bucket(s.Bucket).Object(name).NewWriter(ctx)
	w.ContentType = "application/json"
	w.ChunkSize = 0 // one request for small objects
	if _, err := w.Write(data); err != nil {
		w.Close()
		return nil, fmt.Errorf("upload payload: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("upload payload: %w", err)
	}
	return append(append([]byte{}, refPrefix...), name...), nil
}

// Get turns what was stored back into the payload (downloading it if it is a reference).
func (s *Store) Get(ctx context.Context, stored []byte) ([]byte, error) {
	if !IsRef(stored) {
		return stored, nil
	}
	if s == nil || s.client == nil {
		return nil, errors.New("payload is in GCS but no bucket is configured")
	}
	name := string(stored[len(refPrefix):])
	r, err := s.client.Bucket(s.Bucket).Object(name).NewReader(ctx)
	if err != nil {
		return nil, fmt.Errorf("download payload %s: %w", name, err)
	}
	defer r.Close()
	return io.ReadAll(r)
}

// HasBucket reports whether a GCS bucket is configured.
func (s *Store) HasBucket() bool { return s != nil && s.client != nil }

// OpenObject opens an archive object by its full bucket path.
func (s *Store) OpenObject(ctx context.Context, name string) (io.ReadCloser, error) {
	if !s.HasBucket() {
		return nil, errors.New("no bucket configured")
	}
	return s.client.Bucket(s.Bucket).Object(name).NewReader(ctx)
}

// PutObject writes an object as is (used by the archiver).
func (s *Store) PutObject(ctx context.Context, name, contentType string, data []byte) error {
	if !s.HasBucket() {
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
