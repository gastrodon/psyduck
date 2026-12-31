package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"
)

// ConnectSpec is shared by the file and socket resources, both of which
// accept socket URIs. Durations are resolved once when building the resource.
type ConnectSpec struct {
	Location       string `psy:"location"`
	Create         bool   `psy:"create"`
	ConnectTimeout string `psy:"connect-timeout"`
	ConnectBackoff string `psy:"connect-backoff"`
}

// Dialer bounds the initial connection only. It never retries a read or write.
type Dialer struct {
	timeout time.Duration
	backoff time.Duration
}

var defaultDialer = Dialer{timeout: 3 * time.Second, backoff: 50 * time.Millisecond}

// Resolve validates the dial settings before opening the transport.
func (s ConnectSpec) Resolve() (Dialer, error) {
	if s.Create {
		switch network, _ := scheme(s.Location); network {
		case "unix", "tcp", "udp":
			return Dialer{}, errors.New("create = true is only valid on the listener for socket URIs")
		}
	}

	d := defaultDialer
	var err error
	if s.ConnectTimeout != "" {
		d.timeout, err = time.ParseDuration(s.ConnectTimeout)
		if err != nil || d.timeout < 0 {
			return Dialer{}, fmt.Errorf("connect-timeout must be a non-negative duration, got %q", s.ConnectTimeout)
		}
	}
	if s.ConnectBackoff != "" {
		d.backoff, err = time.ParseDuration(s.ConnectBackoff)
		if err != nil || d.backoff <= 0 {
			return Dialer{}, fmt.Errorf("connect-backoff must be a positive duration, got %q", s.ConnectBackoff)
		}
	}
	return d, nil
}

func (d Dialer) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	var dialer net.Dialer
	if d.timeout == 0 {
		return dialer.DialContext(ctx, network, addr)
	}

	// A single deadline covers both in-flight dials and the waits between them.
	dialCtx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	var lastErr error
	for {
		conn, err := dialer.DialContext(dialCtx, network, addr)
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if dialCtx.Err() != nil && lastErr != nil {
			return nil, lastErr
		}
		if !errors.Is(err, syscall.ECONNREFUSED) && !(network == "unix" && errors.Is(err, os.ErrNotExist)) {
			return nil, err
		}
		lastErr = err
		select {
		case <-dialCtx.Done():
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, lastErr
		case <-time.After(d.backoff):
		}
	}
}
