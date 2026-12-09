package outbound

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/sing/common"
	"github.com/metacubex/sing/common/network"
	"github.com/metacubex/ssh"
)

const sshLifecycleTimeout = 3 * time.Second

type sshLifecycleDialer struct {
	dial func(context.Context, string, string) (net.Conn, error)
}

func (d sshLifecycleDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return d.dial(ctx, network, address)
}

func (sshLifecycleDialer) ListenPacket(context.Context, string, string, netip.AddrPort) (net.PacketConn, error) {
	return nil, errors.New("SSH lifecycle fixture is TCP-only")
}

// The gate is checked after an underlying Read, so a read already waiting in
// the kernel cannot pass a packet through a newly armed gate. Close releases
// both gates; a correct raw-first close must never depend on test cleanup.
type sshLifecycleGateConn struct {
	net.Conn
	readArmed, writeArmed atomic.Bool
	readEntered           chan struct{}
	writeEntered          chan struct{}
	release               chan struct{}
	closed                chan struct{}
	releaseOnce           sync.Once
	closeOnce             sync.Once
}

func newSSHLifecycleGateConn(c net.Conn) *sshLifecycleGateConn {
	return &sshLifecycleGateConn{Conn: c, readEntered: make(chan struct{}, 1), writeEntered: make(chan struct{}, 1), release: make(chan struct{}), closed: make(chan struct{})}
}

func (c *sshLifecycleGateConn) wait(entered chan struct{}) error {
	select {
	case entered <- struct{}{}:
	default:
	}
	select {
	case <-c.release:
		return nil
	case <-c.closed:
		return net.ErrClosed
	}
}

func (c *sshLifecycleGateConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.readArmed.Load() {
		if gateErr := c.wait(c.readEntered); gateErr != nil {
			return 0, gateErr
		}
	}
	return n, err
}

func (c *sshLifecycleGateConn) Write(p []byte) (int, error) {
	if c.writeArmed.Load() {
		if err := c.wait(c.writeEntered); err != nil {
			return 0, err
		}
	}
	return c.Conn.Write(p)
}

func (c *sshLifecycleGateConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func (c *sshLifecycleGateConn) unblock() { c.releaseOnce.Do(func() { close(c.release) }) }

func sshLifecycleReceive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(sshLifecycleTimeout):
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

func sshLifecyclePrivateCount(t *testing.T, s *Ssh, want int) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(sshLifecycleTimeout)
	defer timeout.Stop()
	for {
		s.privateMu.Lock()
		n := len(s.privateTransports)
		s.privateMu.Unlock()
		if n == want {
			return
		}
		select {
		case <-ticker.C:
		case <-timeout.C:
			t.Fatalf("private transport count = %d, want %d", n, want)
		}
	}
}

func sshLifecycleGatedDialer(t *testing.T, s *Ssh) <-chan *sshLifecycleGateConn {
	t.Helper()
	base := s.dialer
	created := make(chan *sshLifecycleGateConn, 16)
	var mu sync.Mutex
	var gates []*sshLifecycleGateConn
	s.dialer = sshLifecycleDialer{dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != s.addr {
			return nil, errors.New("private SSH bypassed configured endpoint")
		}
		raw, err := base.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		gate := newSSHLifecycleGateConn(raw)
		mu.Lock()
		gates = append(gates, gate)
		mu.Unlock()
		created <- gate
		return gate, nil
	}}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, gate := range gates {
			gate.unblock()
			_ = gate.Close()
		}
	})
	return created
}

func TestSSHPrivateLifecycleActualReadGate(t *testing.T) {
	for _, private := range []bool{false, true} {
		t.Run(strconv.FormatBool(private), func(t *testing.T) {
			mode := ""
			if private {
				mode = "1"
			}
			t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", mode)
			f := newSSHFixture(t, nil)
			s := f.adapter(t)
			created := sshLifecycleGatedDialer(t, s)
			a := sshTestDial(t, s)
			first := sshLifecycleReceive(t, created, "first raw transport")
			t.Cleanup(first.unblock)
			sshTestEcho(t, a)
			first.readArmed.Store(true)
			if _, err := a.Write([]byte("held")); err != nil {
				t.Fatal(err)
			}
			sshLifecycleReceive(t, first.readEntered, "actual transport read gate")
			budget := 350 * time.Millisecond
			if private {
				budget = sshLifecycleTimeout
			}
			ctx, cancel := context.WithTimeout(context.Background(), budget)
			defer cancel()
			b, err := s.DialContext(ctx, &C.Metadata{Host: "echo.invalid", DstPort: 443})
			if !private {
				if b != nil {
					_ = b.Close()
				}
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("shared transport escaped gate: %v", err)
				}
			} else {
				if err != nil {
					t.Fatalf("independent transport was blocked by peer: %v", err)
				}
				t.Cleanup(func() { _ = b.Close() })
				sshTestEcho(t, b)
				if n := f.connections.Load(); n != 2 {
					t.Fatalf("got %d SSH transports, want 2", n)
				}
			}
			first.unblock()
			buf := make([]byte, 4)
			readDone := make(chan error, 1)
			go func() { _, err := io.ReadFull(a, buf); readDone <- err }()
			if err := sshLifecycleReceive(t, readDone, "first transport resume"); err != nil || string(buf) != "held" {
				t.Fatalf("first transport did not resume: data=%q err=%v", buf, err)
			}
		})
	}
}

func TestSSHPrivateLifecycleFullCloseUnblocksRawWriter(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	f := newSSHFixture(t, nil)
	s := f.adapter(t)
	created := sshLifecycleGatedDialer(t, s)
	c := sshTestDial(t, s)
	raw := sshLifecycleReceive(t, created, "raw transport")
	raw.writeArmed.Store(true)
	writeDone := make(chan error, 1)
	writeFinished, closeFinished := make(chan struct{}), make(chan struct{})
	closeStarted := false
	t.Cleanup(func() {
		// Run before sshTestDial's connection cleanup, including on failure.
		raw.unblock()
		_ = raw.Close()
		sshLifecycleReceive(t, writeFinished, "blocked writer cleanup")
		if closeStarted {
			sshLifecycleReceive(t, closeFinished, "connection closer cleanup")
		}
	})
	go func() {
		defer close(writeFinished)
		_, err := c.Write([]byte("blocked"))
		writeDone <- err
	}()
	sshLifecycleReceive(t, raw.writeEntered, "blocked raw writer")
	closeDone := make(chan error, 1)
	closeStarted = true
	go func() { defer close(closeFinished); closeDone <- c.Close() }()
	sshLifecycleReceive(t, raw.closed, "raw close before SSH channel close")
	sshLifecycleReceive(t, closeDone, "full connection close")
	sshLifecycleReceive(t, writeDone, "writer released by close")
	sshLifecycleReceive(t, f.closed, "server transport closure")
	sshLifecyclePrivateCount(t, s, 0)
}

// This peer never sends an SSH banner. Its read loop detects actual client
// closure. Cleanup joins accept before taking the socket snapshot.
func sshLifecycleSilentPeer(t *testing.T) (string, <-chan struct{}, <-chan struct{}) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted, closed := make(chan struct{}, 16), make(chan struct{}, 16)
	acceptDone := make(chan struct{})
	var mu sync.Mutex
	var raws []net.Conn
	var workers sync.WaitGroup
	go func() {
		defer close(acceptDone)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			raws = append(raws, c)
			mu.Unlock()
			workers.Add(1)
			accepted <- struct{}{}
			go func() {
				defer workers.Done()
				defer c.Close()
				_, _ = io.Copy(io.Discard, c)
				closed <- struct{}{}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		sshLifecycleReceive(t, acceptDone, "silent peer accept shutdown")
		mu.Lock()
		for _, c := range raws {
			_ = c.Close()
		}
		mu.Unlock()
		done := make(chan struct{})
		go func() { workers.Wait(); close(done) }()
		sshLifecycleReceive(t, done, "silent peer workers")
	})
	return l.Addr().String(), accepted, closed
}

func sshLifecycleAdapterForAddress(t *testing.T, address string) *Ssh {
	t.Helper()
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(port)
	s, err := NewSsh(SshOption{Name: "lifecycle", Server: host, Port: p, UserName: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func sshLifecycleStartDial(s *Ssh, ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() {
		c, err := s.DialContext(ctx, &C.Metadata{Host: "echo.invalid", DstPort: 443})
		if c != nil {
			_ = c.Close()
		}
		done <- err
	}()
	return done
}

func TestSSHPrivateLifecycleHandshakeAdmissionAndClose(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	address, accepted, closed := sshLifecycleSilentPeer(t)
	s := sshLifecycleAdapterForAddress(t, address)
	var pending []<-chan error
	for i := 0; i < 4; i++ {
		pending = append(pending, sshLifecycleStartDial(s, context.Background()))
		sshLifecycleReceive(t, accepted, "admitted TCP handshake")
	}
	if n := len(s.privateHandshakes); n != 4 {
		t.Fatalf("handshake slots occupied = %d, want 4", n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fifth := sshLifecycleStartDial(s, ctx)
	sshLifecyclePrivateCount(t, s, 5)
	cancel()
	if err := sshLifecycleReceive(t, fifth, "cancelled admission waiter"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled admission returned %v", err)
	}
	sshLifecyclePrivateCount(t, s, 4)
	select {
	case <-accepted:
		t.Fatal("fifth handshake bypassed the four-handshake limit")
	default:
	}
	sixth := sshLifecycleStartDial(s, context.Background())
	sshLifecyclePrivateCount(t, s, 5)
	closeDone := make(chan error, 1)
	go func() { closeDone <- s.Close() }()
	sshLifecycleReceive(t, closeDone, "adapter close during authentication")
	for _, done := range append(pending, sixth) {
		if err := sshLifecycleReceive(t, done, "dial stopped by adapter close"); err == nil {
			t.Fatal("pending dial succeeded after adapter close")
		}
	}
	for i := 0; i < 4; i++ {
		sshLifecycleReceive(t, closed, "closed authentication socket")
	}
	sshLifecyclePrivateCount(t, s, 0)
	if n := len(s.privateHandshakes); n != 0 {
		t.Fatalf("adapter close leaked %d handshake slots", n)
	}
	if err := sshLifecycleReceive(t, sshLifecycleStartDial(s, context.Background()), "post-close rejection"); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("post-close dial returned %v", err)
	}
}

func TestSSHPrivateLifecycleCancelledHandshakeClosesRaw(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	address, accepted, closed := sshLifecycleSilentPeer(t)
	s := sshLifecycleAdapterForAddress(t, address)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := sshLifecycleStartDial(s, ctx)
	sshLifecycleReceive(t, accepted, "silent authentication socket")
	cancel()
	if err := sshLifecycleReceive(t, done, "cancelled authentication"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled authentication returned %v", err)
	}
	sshLifecycleReceive(t, closed, "cancelled authentication socket closure")
	sshLifecyclePrivateCount(t, s, 0)
	if n := len(s.privateHandshakes); n != 0 {
		t.Fatalf("cancelled handshake leaked %d slots", n)
	}
}

func TestSSHPrivateLifecycleAdapterCloseDuringChannelOpen(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	f := newSSHFixture(t, func(int32, int) bool { return true })
	s := f.adapter(t)
	done := sshLifecycleStartDial(s, context.Background())
	sshLifecycleReceive(t, f.opened, "unanswered channel open")
	closeDone := make(chan error, 1)
	go func() { closeDone <- s.Close() }()
	sshLifecycleReceive(t, closeDone, "adapter close during channel open")
	if err := sshLifecycleReceive(t, done, "channel open cancelled by adapter close"); err == nil {
		t.Fatal("unanswered channel open succeeded after adapter close")
	}
	sshLifecycleReceive(t, f.closed, "pending channel transport closure")
	sshLifecyclePrivateCount(t, s, 0)
}

func TestSSHPrivateLifecycleLateDialerRawIsReclaimed(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	address, accepted, peerClosed := sshLifecycleSilentPeer(t)
	s := sshLifecycleAdapterForAddress(t, address)
	base := s.dialer
	ready := make(chan *sshLifecycleGateConn, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	s.dialer = sshLifecycleDialer{dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		raw, err := base.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		tracked := newSSHLifecycleGateConn(raw)
		ready <- tracked
		// Deliberately simulate a dialer returning success after cancellation.
		<-release
		return tracked, nil
	}}
	done := sshLifecycleStartDial(s, context.Background())
	raw := sshLifecycleReceive(t, ready, "raw before dialer return")
	sshLifecycleReceive(t, accepted, "late socket accepted")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	unblock()
	if err := sshLifecycleReceive(t, done, "late dial failure"); err == nil {
		t.Fatal("late dial escaped adapter close")
	}
	sshLifecycleReceive(t, raw.closed, "late raw reclaimed")
	sshLifecycleReceive(t, peerClosed, "late peer socket closed")
	sshLifecyclePrivateCount(t, s, 0)
}

func TestSSHPrivateLifecycleSuccessfulDialIgnoresLaterContextCancel(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	f := newSSHFixture(t, nil)
	s := f.adapter(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := s.DialContext(ctx, &C.Metadata{Host: "echo.invalid", DstPort: 443})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	cancel()
	sshTestEcho(t, c)
}

func TestSSHPrivateLifecycleFiveAuthenticatedStreams(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	f := newSSHFixture(t, nil)
	s := f.adapter(t)
	var streams []C.Conn
	for i := 0; i < 5; i++ {
		streams = append(streams, sshTestDial(t, s))
	}
	for _, c := range streams {
		sshTestEcho(t, c)
	}
	if n := f.connections.Load(); n != 5 {
		t.Fatalf("opened %d transports, want 5 concurrent authenticated streams", n)
	}
	if n := len(s.privateHandshakes); n != 0 {
		t.Fatalf("authenticated streams retain %d handshake slots", n)
	}
}

func TestSSHPrivateLifecycleConfigOptionWithoutEnvironment(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "")
	f := newSSHFixture(t, nil)
	host, port, err := net.SplitHostPort(f.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(port)
	s, err := NewSsh(SshOption{
		Name: "configured-private", Server: host, Port: p, UserName: "test",
		HostKey:             []string{string(ssh.MarshalAuthorizedKey(f.signer.PublicKey()))},
		ClientPerConnection: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	a, b := sshTestDial(t, s), sshTestDial(t, s)
	sshTestEcho(t, a)
	sshTestEcho(t, b)
	if n := f.connections.Load(); n != 2 {
		t.Fatalf("explicit option opened %d transports without environment, want 2", n)
	}
	_ = a.Close()
	sshTestEcho(t, b)
}

func TestSSHPrivateLifecycleCloseWriteThroughReturnedConn(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan net.Conn, 1)
	serverDone := make(chan error, 1)
	acceptDone, workerDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(workerDone)
		raw, err := l.Accept()
		if err != nil {
			close(acceptDone)
			serverDone <- err
			return
		}
		accepted <- raw
		close(acceptDone)
		defer raw.Close()
		config := &ssh.ServerConfig{NoClientAuth: true}
		config.AddHostKey(signer)
		server, chans, requests, err := ssh.NewServerConn(raw, config)
		if err != nil {
			serverDone <- err
			return
		}
		defer server.Close()
		go ssh.DiscardRequests(requests)
		incoming, ok := <-chans
		if !ok {
			serverDone <- io.ErrUnexpectedEOF
			return
		}
		ch, requests, err := incoming.Accept()
		if err != nil {
			serverDone <- err
			return
		}
		defer ch.Close()
		go ssh.DiscardRequests(requests)
		data, err := io.ReadAll(ch)
		if err == nil && string(data) != "request" {
			err = io.ErrUnexpectedEOF
		}
		if err == nil {
			_, err = ch.Write([]byte("after-eof"))
		}
		serverDone <- err
	}()
	var serverRaw net.Conn
	t.Cleanup(func() {
		_ = l.Close()
		sshLifecycleReceive(t, acceptDone, "half-close accept loop")
		if serverRaw != nil {
			_ = serverRaw.Close()
		} else {
			select {
			case raw := <-accepted:
				_ = raw.Close()
			default:
			}
		}
		sshLifecycleReceive(t, workerDone, "half-close server worker")
	})
	s := sshLifecycleAdapterForAddress(t, l.Addr().String())
	c := sshTestDial(t, s)
	serverRaw = sshLifecycleReceive(t, accepted, "half-close peer")
	writer, ok := common.Cast[network.WriteCloser](c)
	if !ok {
		t.Fatal("returned C.Conn does not expose CloseWrite")
	}
	if _, err := c.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	if err := writer.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, len("after-eof"))
	readDone := make(chan error, 1)
	go func() { _, err := io.ReadFull(c, response); readDone <- err }()
	if err := sshLifecycleReceive(t, readDone, "response after write EOF"); err != nil {
		t.Fatal(err)
	}
	if string(response) != "after-eof" {
		t.Fatalf("response = %q", response)
	}
	if err := sshLifecycleReceive(t, serverDone, "half-close peer result"); err != nil {
		t.Fatal(err)
	}
}
