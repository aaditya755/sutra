package metrics

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

type databasePools struct {
	primary, namespaceLocks func() *pgxpool.Stat
}

// DatabasePools reports each replica's connection pools from pgx's counters.
// Scraping these metrics does not acquire a connection or query Postgres.
func DatabasePools(primary, namespaceLocks func() *pgxpool.Stat) prometheus.Collector {
	return databasePools{primary: primary, namespaceLocks: namespaceLocks}
}

var (
	poolConnections = prometheus.NewDesc("sutra_db_pool_connections",
		"Postgres connections on this replica by pool and state.", []string{"pool", "state"}, nil)
	poolLimit = prometheus.NewDesc("sutra_db_pool_max_connections",
		"Maximum Postgres connections on this replica by pool.", []string{"pool"}, nil)
	poolEmptyAcquires = prometheus.NewDesc("sutra_db_pool_empty_acquires_total",
		"Successful acquires that waited for a connection because the pool was empty.", []string{"pool"}, nil)
	poolEmptyWait = prometheus.NewDesc("sutra_db_pool_empty_acquire_wait_seconds_total",
		"Time successful acquires spent waiting for a connection from an empty pool.", []string{"pool"}, nil)
	poolCanceledAcquires = prometheus.NewDesc("sutra_db_pool_canceled_acquires_total",
		"Connection acquires canceled by their context.", []string{"pool"}, nil)
)

func (databasePools) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{poolConnections, poolLimit, poolEmptyAcquires, poolEmptyWait, poolCanceledAcquires} {
		ch <- desc
	}
}

func (p databasePools) Collect(ch chan<- prometheus.Metric) {
	collectPool(ch, "primary", p.primary())
	collectPool(ch, "namespace_locks", p.namespaceLocks())
}

func collectPool(ch chan<- prometheus.Metric, name string, stat *pgxpool.Stat) {
	const gauge = prometheus.GaugeValue
	const counter = prometheus.CounterValue
	ch <- prometheus.MustNewConstMetric(poolConnections, gauge, float64(stat.AcquiredConns()), name, "acquired")
	ch <- prometheus.MustNewConstMetric(poolConnections, gauge, float64(stat.IdleConns()), name, "idle")
	ch <- prometheus.MustNewConstMetric(poolConnections, gauge, float64(stat.ConstructingConns()), name, "constructing")
	ch <- prometheus.MustNewConstMetric(poolLimit, gauge, float64(stat.MaxConns()), name)
	ch <- prometheus.MustNewConstMetric(poolEmptyAcquires, counter, float64(stat.EmptyAcquireCount()), name)
	ch <- prometheus.MustNewConstMetric(poolEmptyWait, counter, stat.EmptyAcquireWaitTime().Seconds(), name)
	ch <- prometheus.MustNewConstMetric(poolCanceledAcquires, counter, float64(stat.CanceledAcquireCount()), name)
}
