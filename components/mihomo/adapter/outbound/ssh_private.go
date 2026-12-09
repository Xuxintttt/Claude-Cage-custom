package outbound

import (
	"context"
	"io"
	"net"
	"sync"

	N "github.com/metacubex/mihomo/common/net"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/ssh"
)

// privateSSHTransport owns exactly one forwarded TCP connection, including its
// pending dial. Register before dialing so adapter Close also cancels waiters
// and handshakes. No transport from this mode is put into the shared cache.
type privateSSHTransport struct {
	owner  *Ssh
	cancel context.CancelFunc
	mu     sync.Mutex
	raw    net.Conn
	closed bool
}

func (t *privateSSHTransport) setRaw(raw net.Conn) error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		_ = raw.Close()
		return net.ErrClosed
	}
	t.raw = raw
	t.mu.Unlock()
	return nil
}

func (t *privateSSHTransport) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	raw := t.raw
	t.mu.Unlock()
	t.cancel()
	var err error
	// An SSH channel Close can itself wait on a blocked transport writer.
	// Close the owned socket first to release that writer and all SSH workers.
	if raw != nil {
		err = raw.Close()
	}
	t.owner.privateMu.Lock()
	delete(t.owner.privateTransports, t)
	t.owner.privateMu.Unlock()
	return err
}

type privateSSHConn struct {
	net.Conn
	transport *privateSSHTransport
}

func (c *privateSSHConn) Close() error {
	err := c.transport.Close()
	channelErr := c.Conn.Close()
	if err != nil {
		return err
	}
	return channelErr
}

func (c *privateSSHConn) CloseWrite() error {
	if half, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return io.ErrClosedPipe
}

func (c *privateSSHConn) Upstream() any { return c.Conn }

func (s *Ssh) dialPrivate(ctx context.Context, metadata *C.Metadata) (_ C.Conn, err error) {
	dialCtx, cancel := context.WithCancel(ctx)
	transport := &privateSSHTransport{owner: s, cancel: cancel}
	s.privateMu.Lock()
	if s.privateClosed {
		s.privateMu.Unlock()
		cancel()
		return nil, net.ErrClosed
	}
	s.privateTransports[transport] = struct{}{}
	s.privateMu.Unlock()
	defer func() {
		cancel()
		if err != nil {
			_ = transport.Close()
		}
	}()

	client, err := s.openPrivateClient(dialCtx, transport)
	if err != nil {
		return nil, err
	}
	channel, err := client.DialContext(dialCtx, "tcp", metadata.RemoteAddress())
	if err != nil {
		return nil, err
	}
	// Match DialContext semantics: cancellation ends pending work, not a
	// successfully returned stream. Adapter Close still owns its raw socket.
	if err = dialCtx.Err(); err != nil {
		_ = transport.Close()
		_ = channel.Close()
		return nil, err
	}
	return NewConn(&privateSSHConn{Conn: channel, transport: transport}, s), nil
}

func (s *Ssh) openPrivateClient(ctx context.Context, transport *privateSSHTransport) (_ *ssh.Client, err error) {
	select {
	case s.privateHandshakes <- struct{}{}:
		defer func() { <-s.privateHandshakes }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := s.dialer.DialContext(ctx, "tcp", s.addr)
	if err != nil {
		return nil, err
	}
	if err = transport.setRaw(raw); err != nil {
		return nil, err
	}
	done := N.SetupContextForConn(ctx, raw)
	defer done(&err)
	clientConn, channels, requests, err := ssh.NewClientConn(closeOnWriteErrorConn{Conn: raw}, s.addr, s.config)
	if err != nil {
		return nil, err
	}
	client := ssh.NewClient(clientConn, channels, requests)
	go func() {
		_ = client.Wait()
		_ = transport.Close()
	}()
	return client, nil
}
