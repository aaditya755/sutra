package payload

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"cloud.google.com/go/storage"
	"github.com/google/uuid"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"

	"github.com/debrajrout/sutra/internal/store"
)

// Object listing and deletion for the payload cleanup job (internal/payloadgc).

// PayloadPrefix is where Put writes payload objects. Archive files (archive/...,
// analytics/...) live under other prefixes and are never listed by the cleanup job.
const PayloadPrefix = "payloads/"

// RefObject returns the object name of a stored reference.
func RefObject(stored []byte) (string, bool) {
	if !bytes.HasPrefix(stored, refPrefix) {
		return "", false
	}
	return string(stored[len(refPrefix):]), true
}

// IsPayloadName reports whether name has exactly the form Put writes:
// payloads/<namespace>/<YYYY-MM-DD>/<uuid>. Anything else is not ours to delete.
func IsPayloadName(name string) bool {
	rest, ok := strings.CutPrefix(name, PayloadPrefix)
	if !ok {
		return false
	}
	i := strings.LastIndexByte(rest, '/')
	if i <= 0 {
		return false
	}
	id := rest[i+1:]
	rest = rest[:i]
	j := strings.LastIndexByte(rest, '/')
	if j <= 0 { // the namespace must not be empty
		return false
	}
	date := rest[j+1:]
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return false
	}
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id // canonical lower-case form only
}

// ListPayloads lists up to max payload objects with names after the given one, in
// name order. done = the listing reached the end.
func (s *Store) ListPayloads(ctx context.Context, after string, max int) ([]store.PayloadObject, bool, error) {
	if !s.HasBucket() {
		return nil, true, errors.New("no bucket configured")
	}
	q := &storage.Query{Prefix: PayloadPrefix, StartOffset: after}
	if err := q.SetAttrSelection([]string{"Name", "Generation", "Size", "Created"}); err != nil {
		return nil, false, err
	}
	it := s.client.Bucket(s.Bucket).Objects(ctx, q)
	var out []store.PayloadObject
	for len(out) < max {
		a, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return out, true, nil
		}
		if err != nil {
			return nil, false, err
		}
		if a.Name <= after { // StartOffset is inclusive
			continue
		}
		out = append(out, store.PayloadObject{Name: a.Name, Generation: a.Generation, Size: a.Size, Created: a.Created})
	}
	return out, false, nil
}

// DeleteResult is what a conditional delete did.
type DeleteResult int

const (
	Deleted DeleteResult = iota // the object (that generation) was deleted
	Gone                        // the object did not exist any more
	Changed                     // the object has another generation now: kept
)

// DeleteIfGeneration deletes name only if its live generation is still gen.
func (s *Store) DeleteIfGeneration(ctx context.Context, name string, gen int64) (DeleteResult, error) {
	if !s.HasBucket() {
		return 0, errors.New("no bucket configured")
	}
	err := s.client.Bucket(s.Bucket).Object(name).If(storage.Conditions{GenerationMatch: gen}).Delete(ctx)
	var ge *googleapi.Error
	switch {
	case err == nil:
		return Deleted, nil
	case errors.Is(err, storage.ErrObjectNotExist):
		return Gone, nil
	case errors.As(err, &ge) && ge.Code == http.StatusPreconditionFailed:
		return Changed, nil
	}
	return 0, err
}

// Exists reports whether the object exists (a cheap metadata read).
func (s *Store) Exists(ctx context.Context, name string) (bool, error) {
	if !s.HasBucket() {
		return false, errors.New("no bucket configured")
	}
	_, err := s.client.Bucket(s.Bucket).Object(name).Attrs(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return false, nil
	}
	return err == nil, err
}

// ErrNoBucketAccess means the bucket's settings could not be read (the server's
// account lacks storage.buckets.get). Not fatal: the check is only a warning.
var ErrNoBucketAccess = errors.New("no permission to read the bucket's settings (storage.buckets.get)")

// SoftDeleteRetention returns the bucket's soft-delete retention (0 = soft delete off).
func (s *Store) SoftDeleteRetention(ctx context.Context) (time.Duration, error) {
	if !s.HasBucket() {
		return 0, errors.New("no bucket configured")
	}
	a, err := s.client.Bucket(s.Bucket).Attrs(ctx)
	var ge *googleapi.Error
	if errors.As(err, &ge) && (ge.Code == http.StatusForbidden || ge.Code == http.StatusUnauthorized) {
		return 0, ErrNoBucketAccess
	}
	if err != nil {
		return 0, err
	}
	if a.SoftDeletePolicy == nil {
		return 0, nil
	}
	return a.SoftDeletePolicy.RetentionDuration, nil
}
