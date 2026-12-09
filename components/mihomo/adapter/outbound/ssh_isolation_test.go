package outbound

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/ssh"
)

// A real SSH peer: all forwarded connections echo, except those deliberately
// left unanswered. Channels synchronize the tests; timers only bound failures.
type sshFixture struct {
	listener    net.Listener
	signer      ssh.Signer
	connections atomic.Int32
	channels    atomic.Int32
	mu          sync.Mutex
	raw         []net.Conn
	wg          sync.WaitGroup
	unanswered  func(int32, int) bool
	opened      chan int32
	closed      chan int32
}

func newSSHFixture(t *testing.T, unanswered func(int32, int) bool) *sshFixture {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &sshFixture{listener: l, signer: signer, unanswered: unanswered, opened: make(chan int32, 64), closed: make(chan int32, 64)}
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		for {
			raw, err := l.Accept()
			if err != nil {
				return
			}
			id := f.connections.Add(1)
			f.mu.Lock()
			f.raw = append(f.raw, raw)
			f.mu.Unlock()
			f.wg.Add(1)
			go func() {
				defer f.wg.Done()
				defer raw.Close()
				defer func() { f.closed <- id }()
				config := &ssh.ServerConfig{NoClientAuth: true}
				config.AddHostKey(signer)
				server, channels, requests, err := ssh.NewServerConn(raw, config)
				if err != nil {
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(requests)
				n := 0
				for ch := range channels {
					n++
					f.channels.Add(1)
					f.opened <- id
					if f.unanswered != nil && f.unanswered(id, n) {
						continue
					}
					if ch.ChannelType() != "direct-tcpip" {
						_ = ch.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					c, requests, err := ch.Accept()
					if err != nil {
						return
					}
					go ssh.DiscardRequests(requests)
					f.wg.Add(1)
					go func() { defer f.wg.Done(); defer c.Close(); _, _ = io.Copy(c, c) }()
				}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		f.mu.Lock()
		for _, c := range f.raw {
			_ = c.Close()
		}
		f.mu.Unlock()
		finished := make(chan struct{})
		go func() { f.wg.Wait(); close(finished) }()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("SSH fixture did not shut down")
		}
	})
	return f
}

func (f *sshFixture) adapter(t *testing.T) *Ssh {
	t.Helper()
	host, port, _ := net.SplitHostPort(f.listener.Addr().String())
	p, _ := strconv.Atoi(port)
	s, err := NewSsh(SshOption{Name: "test", Server: host, Port: p, UserName: "test", HostKey: []string{string(ssh.MarshalAuthorizedKey(f.signer.PublicKey()))}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func sshTestDial(t *testing.T, s *Ssh) C.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := s.DialContext(ctx, &C.Metadata{Host: "echo.invalid", DstPort: 443})
	if err != nil {
		t.Fatalf("forwarded TCP dial failed: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func sshTestEcho(t *testing.T, c net.Conn) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		if _, err := c.Write([]byte("ok")); err != nil {
			done <- err
			return
		}
		buf := make([]byte, 2)
		_, err := io.ReadFull(c, buf)
		if err == nil && string(buf) != "ok" {
			err = io.ErrUnexpectedEOF
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("echo timed out")
	}
}

func TestSSHDefaultSharesTransport(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "")
	f := newSSHFixture(t, nil)
	s := f.adapter(t)
	a, b := sshTestDial(t, s), sshTestDial(t, s)
	sshTestEcho(t, a)
	sshTestEcho(t, b)
	if n := f.connections.Load(); n != 1 {
		t.Fatalf("default opened %d transports, want 1", n)
	}
}

func TestSSHPrivateSurvivesUnresponsiveExistingTransport(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	f := newSSHFixture(t, func(id int32, n int) bool { return id == 1 && n > 1 })
	s := f.adapter(t)
	a := sshTestDial(t, s)
	sshTestEcho(t, a)
	b := sshTestDial(t, s)
	sshTestEcho(t, b)
	if n := f.connections.Load(); n != 2 {
		t.Fatalf("private mode opened %d transports, want 2", n)
	}
	_ = a.Close()
	sshTestEcho(t, b)
}

func TestSSHPrivateCancelledOpenClosesOwnedTransport(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	f := newSSHFixture(t, func(int32, int) bool { return true })
	s := f.adapter(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		c, err := s.DialContext(ctx, &C.Metadata{Host: "echo.invalid", DstPort: 443})
		if c != nil {
			_ = c.Close()
		}
		done <- err
	}()
	select {
	case <-f.opened:
	case <-time.After(3 * time.Second):
		t.Fatal("channel was not requested")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled dial succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dial ignored cancellation")
	}
	select {
	case <-f.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel left SSH transport alive")
	}
}

func TestSSHPrivateAdapterCloseClosesStreams(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	f := newSSHFixture(t, nil)
	s := f.adapter(t)
	a, b := sshTestDial(t, s), sshTestDial(t, s)
	_ = s.Close()
	for _, c := range []net.Conn{a, b} {
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		_, err := c.Read(make([]byte, 1))
		if err == nil {
			t.Fatal("stream survived adapter close")
		}
		if e, ok := err.(net.Error); ok && e.Timeout() {
			t.Fatal("stream stayed open until timeout")
		}
	}
}

func TestSSHPrivateHostKeyPinEnforced(t *testing.T) {
	t.Setenv("MIHOMO_SSH_CLIENT_PER_CONNECTION", "1")
	f := newSSHFixture(t, nil)
	s := f.adapter(t)
	s.config.HostKeyCallback = func(string, net.Addr, ssh.PublicKey) error { return io.ErrUnexpectedEOF }
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := s.DialContext(ctx, &C.Metadata{Host: "echo.invalid", DstPort: 443})
	if c != nil {
		_ = c.Close()
	}
	if err == nil {
		t.Fatal("private transport ignored host key callback")
	}
}
