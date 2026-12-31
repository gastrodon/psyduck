package transport

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestConnectSpec(t *testing.T) {
	for _, spec := range []ConnectSpec{
		{ConnectTimeout: "-1s"}, {ConnectTimeout: "bad"},
		{ConnectBackoff: "0"}, {ConnectBackoff: "-1ms"}, {ConnectBackoff: "bad"},
	} {
		if _, err := spec.Resolve(); err == nil {
			t.Errorf("accepted invalid options: %+v", spec)
		}
	}
	d, err := (ConnectSpec{ConnectTimeout: "0", ConnectBackoff: "20ms"}).Resolve()
	if err != nil || d.timeout != 0 || d.backoff != 20*time.Millisecond {
		t.Fatalf("unexpected dialer: %+v, %v", d, err)
	}
	for _, loc := range []string{"input.txt", "file://input.txt"} {
		if _, err := (ConnectSpec{Location: loc, Create: true}).Resolve(); err != nil {
			t.Errorf("create on local file %q: %v", loc, err)
		}
	}
}

func TestConnectTimeoutPreservesDialError(t *testing.T) {
	// Absolute temporary paths can exceed the Unix socket path limit on macOS.
	t.Chdir(t.TempDir())
	d := Dialer{timeout: 30 * time.Millisecond, backoff: time.Second}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	start := time.Now()
	_, err := d.OpenReader(ctx, "unix://missing.sock", false)
	if !errors.Is(err, os.ErrNotExist) || time.Since(start) < d.timeout {
		t.Fatalf("expected missing socket error after timeout, got %v after %v", err, time.Since(start))
	}
}

func TestConnectCancellationInterruptsBackoff(t *testing.T) {
	t.Chdir(t.TempDir())
	d := Dialer{timeout: 3 * time.Second, backoff: time.Second}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	timer := time.AfterFunc(20*time.Millisecond, cancel)
	defer timer.Stop()
	start := time.Now()
	_, err := d.OpenWriter(ctx, "unix://missing.sock", false)
	if !errors.Is(err, context.Canceled) || time.Since(start) >= d.backoff {
		t.Fatalf("expected prompt cancellation, got %v after %v", err, time.Since(start))
	}
}

func TestConnectFailFast(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "missing")
	if _, err := defaultDialer.OpenReader(ctx, "file://"+path, false); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("file: %v", err)
	}
	var addrErr *net.AddrError
	if _, err := defaultDialer.OpenWriter(ctx, "tcp://missing-port", false); !errors.As(err, &addrErr) {
		t.Errorf("malformed address: %v", err)
	}
}

func TestConnectRefusedTCP(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	// A zero timeout makes a single attempt even on a refused connection.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	if _, err := (Dialer{}).OpenReader(ctx, "tcp://"+addr, false); !errors.Is(err, syscall.ECONNREFUSED) {
		t.Errorf("single attempt: %v", err)
	}

	// The default policy lets the same reader start before its peer.
	result := make(chan error, 1)
	go func() {
		r, err := defaultDialer.OpenReader(ctx, "tcp://"+addr, false)
		if err == nil {
			r.Close()
		}
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("dial finished before listener started: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	ln, err = net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
