package payload

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"cloud.google.com/go/storage"
	"github.com/google/uuid"
	"github.com/debrajrout/sutra/internal/supervisor"
	"google.golang.org/api/iterator"
)

// DeleteNamespace removes live and versioned objects from the configured bucket.
// GCS soft-delete and retention policies still apply to deleted generations.
func (s *Store) DeleteNamespace(ctx context.Context, ns string, archiveObjects []string) error {
	bucket := s.client.Bucket(s.Bucket)
	prefix := "payloads/" + ns + "/"
	if err := deleteMatching(ctx, bucket, prefix, func(name string) bool {
		// Legacy namespace names could contain slashes. Match only objects
		// written directly for this namespace, never a nested namespace.
		date, id, ok := strings.Cut(strings.TrimPrefix(name, prefix), "/")
		if !ok {
			return false
		}
		_, dateErr := time.Parse("2006-01-02", date)
		_, idErr := uuid.Parse(id)
		return dateErr == nil && idErr == nil
	}); err != nil {
		return err
	}
	for _, object := range archiveObjects {
		supervisor.Beat(ctx)
		if err := deleteMatching(ctx, bucket, object, func(name string) bool { return name == object }); err != nil {
			return err
		}
	}
	return nil
}

func deleteMatching(ctx context.Context, bucket *storage.BucketHandle, prefix string, match func(string) bool) error {
	it := bucket.Objects(ctx, &storage.Query{Prefix: prefix, Versions: true})
	for {
		supervisor.Beat(ctx)
		attr, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("list namespace objects: %w", err)
		}
		if !match(attr.Name) {
			continue
		}
		if err := bucket.Object(attr.Name).Generation(attr.Generation).Delete(ctx); err != nil && !errors.Is(err, storage.ErrObjectNotExist) {
			return fmt.Errorf("delete namespace object: %w", err)
		}
	}
}
