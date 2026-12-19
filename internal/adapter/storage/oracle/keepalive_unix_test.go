//go:build unix && (!windows || goora)

package oracle

import (
	"net"
	"syscall"
	"testing"
)

// The dialer the adapter installs must actually be used by go-ora, and the sockets
// it produces must have SO_KEEPALIVE on.
func TestGoOraUsesTheKeepAliveDialer(t *testing.T) {
	e := itAdapter(t)
	rec := &recordingDialer{inner: *keepAliveDialer()}
	e.oa.dialer = rec
	_ = e.oa.Close(e.ctx)
	if err := e.oa.Connect(e.ctx); err != nil {
		t.Fatal(err)
	}
	if rec.calls.Load() == 0 {
		t.Fatal("go-ora did not dial through the adapter's dialer")
	}
	conn := *rec.last.Load()
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		t.Fatalf("connection is %T, want *net.TCPConn", conn)
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var on int
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		on, sockErr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_KEEPALIVE)
	}); err != nil || sockErr != nil {
		t.Fatalf("read SO_KEEPALIVE: %v %v", err, sockErr)
	}
	if on == 0 {
		t.Fatal("SO_KEEPALIVE is off on the Oracle socket")
	}
}
