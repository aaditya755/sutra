package metrics

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/debrajrout/sutra/internal/store"
)

type notificationCollector struct{ snapshot func() store.NotifyStats }

// Notifications exposes per-replica counters only when batching is enabled.
func Notifications(snapshot func() store.NotifyStats) prometheus.Collector {
	return notificationCollector{snapshot}
}

var (
	pendingHints  = prometheus.NewDesc("sutra_notify_pending", "Committed hints waiting for the batcher.", nil, nil)
	hintCapacity  = prometheus.NewDesc("sutra_notify_capacity", "Capacity of the notification buffer.", nil, nil)
	hintDrops     = prometheus.NewDesc("sutra_notify_overflow_total", "Hints dropped due to a full buffer.", nil, nil)
	sentHints     = prometheus.NewDesc("sutra_notify_sent_total", "Distinct hints sent across successful batches.", nil, nil)
	notifyBatches = prometheus.NewDesc("sutra_notify_batches_total", "PostgreSQL notification batch attempts by outcome.", []string{"result"}, nil)
)

func (notificationCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{pendingHints, hintCapacity, hintDrops, sentHints, notifyBatches} {
		ch <- d
	}
}

func (c notificationCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.snapshot()
	ch <- prometheus.MustNewConstMetric(pendingHints, prometheus.GaugeValue, float64(s.Pending))
	ch <- prometheus.MustNewConstMetric(hintCapacity, prometheus.GaugeValue, float64(s.Capacity))
	ch <- prometheus.MustNewConstMetric(hintDrops, prometheus.CounterValue, float64(s.Dropped))
	ch <- prometheus.MustNewConstMetric(sentHints, prometheus.CounterValue, float64(s.Sent))
	ch <- prometheus.MustNewConstMetric(notifyBatches, prometheus.CounterValue, float64(s.Batches), "success")
	ch <- prometheus.MustNewConstMetric(notifyBatches, prometheus.CounterValue, float64(s.Failed), "error")
}
