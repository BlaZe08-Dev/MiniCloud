package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestRegisterDBMetrics (ADR-0028 Section 5.2): the pool series mirror pgxpool.Stat at scrape time and
// the returned observer feeds minicloud_db_query_duration_seconds by op. The pool never connects
// (MinConns 0, nothing acquired), so no database is needed.
func TestRegisterDBMetrics(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://nobody@127.0.0.1:1/never_test")
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 7
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	reg := metrics.NewRegistry()
	obs := registerDBMetrics(reg, pool)
	obs("GetJob", 3*time.Millisecond)
	var b bytes.Buffer
	if _, err := reg.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`minicloud_db_pool_conns{state="max"} 7`,
		`minicloud_db_pool_conns{state="acquired"} 0`,
		`minicloud_db_pool_acquires_total{result="canceled"} 0`,
		`minicloud_db_pool_acquire_seconds_total 0`,
		`minicloud_db_pool_empty_acquire_wait_seconds_total 0`,
		`minicloud_db_query_duration_seconds_bucket{op="GetJob",le="0.005"} 1`,
		`minicloud_db_query_duration_seconds_count{op="GetJob"} 1`,
	} {
		if !strings.Contains(b.String(), "\n"+line+"\n") {
			t.Errorf("missing %q", line)
		}
	}
}
