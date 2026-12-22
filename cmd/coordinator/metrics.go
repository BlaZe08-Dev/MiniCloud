package main

import (
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

// registerDBMetrics registers the database series of ADR-0028 Section 5.2 on reg: the pool figures
// from pgxpool.Stat, read at each scrape, and the query histogram, fed by the observer it returns
// (postgres.WithQueryObserver). The op label is a repository method name, a fixed list in code.
func registerDBMetrics(reg *metrics.Registry, pool *pgxpool.Pool) postgres.QueryObserver {
	conns := reg.NewGauge("minicloud_db_pool_conns", "Database pool connections by state (pgxpool.Stat).",
		metrics.Label{Name: "state", Values: []string{"acquired", "idle", "constructing", "total", "max"}})
	acquires := reg.NewCounter("minicloud_db_pool_acquires_total", "Pool acquires: ok is every successful one, empty those that waited for a connection, canceled those cancelled while waiting.",
		metrics.Label{Name: "result", Values: []string{"ok", "empty", "canceled"}})
	acquireSecs := reg.NewCounter("minicloud_db_pool_acquire_seconds_total", "Total time spent in successful pool acquires.")
	emptyWait := reg.NewCounter("minicloud_db_pool_empty_acquire_wait_seconds_total", "Total time successful acquires waited for a connection.")
	query := reg.NewHistogram("minicloud_db_query_duration_seconds", "Duration of a repository method by name.", metrics.DefaultBuckets,
		metrics.Label{Name: "op"})
	reg.OnScrape(func() {
		st := pool.Stat()
		conns.Set(float64(st.AcquiredConns()), "acquired")
		conns.Set(float64(st.IdleConns()), "idle")
		conns.Set(float64(st.ConstructingConns()), "constructing")
		conns.Set(float64(st.TotalConns()), "total")
		conns.Set(float64(st.MaxConns()), "max")
		acquires.Set(float64(st.AcquireCount()), "ok")
		acquires.Set(float64(st.EmptyAcquireCount()), "empty")
		acquires.Set(float64(st.CanceledAcquireCount()), "canceled")
		acquireSecs.Set(st.AcquireDuration().Seconds())
		emptyWait.Set(st.EmptyAcquireWaitTime().Seconds())
	})
	return func(op string, d time.Duration) { query.Observe(d.Seconds(), op) }
}
