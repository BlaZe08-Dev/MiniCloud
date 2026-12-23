package main

import (
	"net"
	"net/netip"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestConnLimits_MapsEverySetting: each setting reaches its own limit (distinct values).
func TestConnLimits_MapsEverySetting(t *testing.T) {
	exempt := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	got := connLimits(&config.CoordinatorConfig{MaxConns: 1, MaxConnsPerAddress: 2, AuthFailuresBeforeBan: 3, AuthFailureWindow: 4,
		AuthBanDuration: 5, LimitExemptAddresses: exempt, LimitIPv6Prefix: 6, LimitTableMax: 7})
	want := api.ConnLimits{MaxConns: 1, MaxConnsPerAddress: 2, AuthFailuresBeforeBan: 3, AuthFailureWindow: 4,
		AuthBanDuration: 5, Exempt: exempt, IPv6Prefix: 6, TableMax: 7}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i, v := 0, reflect.ValueOf(got); i < v.NumField(); i++ {
		if v.Field(i).IsZero() {
			t.Errorf("%s is not mapped", v.Type().Field(i).Name)
		}
	}
}

// TestMultiAddr_PerAddressCountShared: a source address has one count over all listen addresses.
func TestMultiAddr_PerAddressCountShared(t *testing.T) {
	a, b := freeAddr(t), freeAddr(t)
	svc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	server := api.NewServer(a, svc, api.WithLocalOnly(true))
	lns, err := listenAll([]string{a, b}, nil, remoteLimit(api.ConnLimits{MaxConns: 50, MaxConnsPerAddress: 2, TableMax: 100}))
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, ln := range lns {
		wg.Go(func() { _ = server.Serve(acceptSignal{ln, accepted}) })
	}
	t.Cleanup(func() { _ = server.Shutdown(t.Context()); wg.Wait() })

	var held []net.Conn
	for _, addr := range []string{a, b} {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.Write([]byte("GET /healthz HTTP/1.1\r\n")) // half a request holds the slot
		held = append(held, c)
		select {
		case <-accepted:
		case <-time.After(5 * time.Second):
			t.Fatalf("held connection on %s not accepted", addr)
		}
	}
	for _, addr := range []string{a, b} {
		if err := auditGet(addr, time.Second); err == nil {
			t.Fatalf("3rd connection of the address was served on %s: the listeners do not share its count", addr)
		}
	}
	held[1].Close()
	if err := getWithin(a, 5*time.Second); err != nil {
		t.Fatalf("closing the connection on %s did not free the count on %s: %v", b, a, err)
	}
}
