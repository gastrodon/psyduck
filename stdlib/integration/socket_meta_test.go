package integration

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gastrodon/psyduck/stdlib/consume"
	"github.com/gastrodon/psyduck/stdlib/produce"
)

func TestCreateOnSocketDial(t *testing.T) {
	for _, loc := range []string{"unix://bus.sock", "tcp://localhost:1234", "udp://localhost:1234"} {
		parse := parser(delimitCfg(loc, true))
		_, socketIn := produce.Socket(t.Context(), parse)
		_, socketOut := consume.Socket(t.Context(), parse)
		_, fileIn := produce.File(t.Context(), parse)
		_, fileOut := consume.File(t.Context(), parse)
		for resource, err := range map[string]error{
			"produce socket": socketIn, "consume socket": socketOut,
			"produce file": fileIn, "consume file": fileOut,
		} {
			if err == nil || !strings.Contains(err.Error(), "create") || !strings.Contains(err.Error(), "listen") {
				t.Errorf("%s %s: want a listener-only create error, got %v", resource, loc, err)
			}
		}
	}
}

// TestSocketMetaRoundTrip exercises the unix-socket transport path that the
// socket→meta-producer pattern sits on: a listen producer reads newline-framed
// messages written by a socket consumer into the same socket. Every sent message
// must be received exactly once and the consumer must exit cleanly after its
// source closes.
func TestSocketMetaRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Run("missing", socketMetaRoundTrip)
	t.Run("stale", func(t *testing.T) {
		// Leave the socket file behind as if a previous listener crashed.
		ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: "meta.sock", Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		ln.SetUnlinkOnClose(false)
		if err := ln.Close(); err != nil {
			t.Fatal(err)
		}
		socketMetaRoundTrip(t)
	})
}

func socketMetaRoundTrip(t *testing.T) {
	const sock = "unix://meta.sock"

	lp, err := produce.Listen(context.Background(), parser(delimitCfg(sock, true)))
	if err != nil {
		t.Fatalf("listen producer: %v", err)
	}
	cw, err := consume.Socket(context.Background(), parser(delimitCfg(sock, false)))
	if err != nil {
		t.Fatalf("socket consumer: %v", err)
	}
	want := []string{
		`produce "constant" "a" { value = "1" }`,
		`produce "constant" "b" { value = "2" }`,
	}
	recv := make(chan []byte, len(want))
	cerrs := make(chan error, 1)
	cdone := make(chan struct{})
	go cw(t.Context(), recv, cerrs, cdone)

	for _, m := range want {
		recv <- []byte(m)
	}
	close(recv)

	// Give the writer a head start, as can happen when the CLI launches
	// independent pipelines concurrently. It must wait for the listener.
	select {
	case <-cdone:
		t.Fatalf("consumer exited before listener started: %v", <-cerrs)
	case <-time.After(25 * time.Millisecond):
	}
	send := make(chan []byte)
	lerrs := make(chan error, 1)
	go lp(t.Context(), send, lerrs)
	// Let the listener close its relative socket before restoring the cwd.
	t.Cleanup(func() {
		for err := range lerrs {
			t.Error(err)
		}
	})

	// Consumer must signal done after its source closes — verify no hang.
	select {
	case <-cdone:
		if err := <-cerrs; err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("consumer did not close done after recv closed")
	}

	got := readN(t, send, len(want), 2*time.Second)
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("msg[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
