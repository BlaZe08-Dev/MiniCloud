package main

// Scenario load, -load-limits: what a user meets with the default limits. It runs the shipped
// coordinator with no limit changed, except where the first limit hides the next one.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// dockerBridgeIP is this machine's address on the Docker bridge: connections to it are not loopback
// (which no connection limit counts) and no other computer can reach it.
func dockerBridgeIP() (string, error) {
	ifc, err := net.InterfaceByName("docker0")
	if err != nil {
		return "", fmt.Errorf("the connection limits need the interface docker0: %w", err)
	}
	addrs, err := ifc.Addrs()
	if err != nil {
		return "", err
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			return n.IP.String(), nil
		}
	}
	return "", errors.New("docker0 has no private IPv4 address")
}

func (e *loadEnv) runLimits(ctx context.Context, w io.Writer) error {
	ip, err := dockerBridgeIP()
	if err != nil {
		return err
	}
	for _, p := range []struct {
		title    string
		workers  int
		settings []string
	}{
		{"default settings, all workers from one address", 80, nil},
		{"MINICLOUD_MAX_CONNS_PER_ADDRESS=0 (stands for workers on many addresses)", 280, []string{"MINICLOUD_MAX_CONNS_PER_ADDRESS=0"}},
	} {
		if err := e.connLimit(ctx, w, ip, p.title, p.workers, p.settings); err != nil {
			return err
		}
	}
	for _, withTLS := range []bool{true, false} {
		if err := e.jobLimit(ctx, w, withTLS); err != nil {
			return err
		}
	}
	return nil
}

// withCluster runs f against the shipped coordinator on a private schema.
func (e *loadEnv) withCluster(ctx context.Context, withTLS bool, ip string, settings []string, f func(*cluster) error) error {
	dir, err := os.MkdirTemp("", "mcload-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	schemaURL, _, drop, err := newSchema(ctx, e.dbURL)
	if err != nil {
		return err
	}
	defer drop()
	c, err := startCoordinator(ctx, e.shipped, dir, schemaURL, withTLS, false, ip, settings)
	if err != nil {
		return err
	}
	defer c.stop()
	return f(c)
}

func (e *loadEnv) connLimit(ctx context.Context, w io.Writer, ip, title string, workers int, settings []string) error {
	return e.withCluster(ctx, true, ip, settings, func(c *cluster) error {
		cfgs, err := c.workerConfigs(ctx, workers, "https://"+net.JoinHostPort(ip, c.port))
		if err != nil {
			return err
		}
		log := newAgentLog()
		slog.SetDefault(slog.New(log))
		stop := startAgents(ctx, cfgs, log)
		ok := sleepCtx(ctx, 15*time.Second)
		n, err := c.api.WorkerCount("sim-")
		log.mu.Lock()
		msgs := maps.Clone(log.msgs)
		log.mu.Unlock()
		stop()
		if !ok {
			return errInterrupted
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "\n## Connections: %s\n%d of %d workers registered after 15 s\n", title, n, workers)
		printCounts(w, "worker log", msgs)
		printCounts(w, "coordinator log", coordinatorWarnings(c.logFile()))
		return nil
	})
}

// jobLimit submits jobs, with no worker present, until an open-job limit answers.
func (e *loadEnv) jobLimit(ctx context.Context, w io.Writer, withTLS bool) error {
	return e.withCluster(ctx, withTLS, "", nil, func(c *cluster) error {
		fmt.Fprintf(w, "\n## Waiting jobs: default settings, authentication %v\n", withTLS)
		start, seen := time.Now(), map[string]bool{}
		for accepted := 0; ctx.Err() == nil; {
			code, data, _, err := c.api.do("POST", "/v1/jobs", map[string]any{"task_type": "echo", "payload": map[string]any{"message": "limit"}})
			if err != nil {
				return err
			}
			if code == http.StatusCreated {
				accepted++
				continue
			}
			msg := fmt.Sprintf("HTTP %d %s", code, strings.TrimSpace(string(data)))
			if key := generalise(msg); !seen[key] {
				seen[key] = true
				fmt.Fprintf(w, "after %d accepted jobs in %.1f s: %s\n", accepted, time.Since(start).Seconds(), msg)
			}
			if !strings.Contains(msg, "RATE_LIMITED") {
				return nil
			}
			sleepCtx(ctx, time.Second)
		}
		return errInterrupted
	})
}

func printCounts(w io.Writer, title string, m map[string]int) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s, %d times: %s\n", title, m[k], k)
	}
}
