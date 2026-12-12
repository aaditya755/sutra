package sutra

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// BuildQueue returns the physical queue shared by starters and workers of one
// compatible build. Pass it to StartOptions.Queue and NewWorker. The persisted
// queue keeps existing runs on that build even after cache loss. Keep its workers
// running until all those runs drain. Explicit activity/child queues are independent.
func BuildQueue(queue, buildID string) (string, error) {
	if strings.TrimSpace(queue) == "" || strings.TrimSpace(buildID) == "" || strings.Contains(queue, "@") || strings.Contains(buildID, "@") {
		return "", fmt.Errorf("sutra: queue and build ID must be nonblank and cannot contain @")
	}
	q := queue + "@" + buildID
	if len(q) > 512 || !utf8.ValidString(q) || strings.ContainsRune(q, 0) || strings.ContainsAny(q, "/?#") {
		return "", fmt.Errorf("sutra: invalid build queue (use a URL-safe name up to 512 bytes)")
	}
	return q, nil
}
