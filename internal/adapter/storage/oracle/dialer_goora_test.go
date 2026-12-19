//go:build !windows || goora

package oracle

import (
	"context"
	"net"
	"sync/atomic"
)

// recordingDialer wraps a dialer and counts the connections go-ora dials through it.
type recordingDialer struct {
	inner net.Dialer
	calls atomic.Int32
	last  atomic.Pointer[net.Conn]
}

func (d *recordingDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d.calls.Add(1)
	c, err := d.inner.DialContext(ctx, network, address)
	if err == nil {
		d.last.Store(&c)
	}
	return c, err
}
