package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// BulkItems counts bulk-operation items finished on this replica, by action and
// result (succeeded, skipped, failed).
var BulkItems = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "sutra_bulk_items_total", Help: "Bulk operation items processed, by action and result."}, []string{"action", "result"})
