// SPDX-License-Identifier: Apache-2.0
package dns

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// Every listener and dial in these regression tests is IPv4 loopback. The
// fallback resolver is also replaced, so a wiring regression cannot send a
// test name to the machine's actual DNS service.
func localDNSDialer(t *testing.T) *net.Dialer {
	t.Helper()
	previous := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("test forbids system DNS")
	}}
	t.Cleanup(func() { net.DefaultResolver = previous })
	return &net.Dialer{Timeout: time.Second, Control: func(_ string, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil || host != "127.0.0.1" {
			return errors.New("test forbids non-loopback dialing")
		}
		return nil
	}}
}

func serveLocalDNS(t *testing.T, network string, handler dns.Handler) string {
	t.Helper()
	server := &dns.Server{Handler: handler}
	var address string
	if network == "udp" {
		conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		server.PacketConn, address = conn, conn.LocalAddr().String()
		t.Cleanup(func() { _ = conn.Close() })
	} else {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		server.Listener, address = listener, listener.Addr().String()
		t.Cleanup(func() { _ = listener.Close() })
	}
	started, finished := make(chan struct{}), make(chan error, 1)
	server.NotifyStartedFunc = func() { close(started) }
	go func() { finished <- server.ActivateAndServe() }()
	select {
	case <-started:
	case err := <-finished:
		t.Fatalf("DNS server failed to start: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("DNS server start timeout")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = server.ShutdownContext(ctx)
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Error("DNS server stop timeout")
		}
	})
	return address
}

func handlerWithLocalUpstream(t *testing.T, dialer *net.Dialer, hits *atomic.Int64) *Handler {
	t.Helper()
	upstream := serveLocalDNS(t, "udp", dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		if q.Question[0].Name != "example.invalid." {
			t.Errorf("unexpected test name %q", q.Question[0].Name)
		}
		hits.Add(1)
		_ = w.WriteMsg(new(dns.Msg).SetReply(q))
	}))
	_, port, err := net.SplitHostPort(upstream)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := NewHandler(HandlerOptions{
		UpstreamServers: []string{"127.0.0.1"},
		StaticHosts:     map[string]string{"example.invalid": "192.0.2.1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := raw.(*Handler)
	handler.clientConfig.Port = port
	for _, client := range handler.clients {
		client.Dialer, client.Timeout = dialer, time.Second
	}
	return handler
}

func TestCageDNSRealTransportsNeverBypassExchange(t *testing.T) {
	previous := Exchange
	t.Cleanup(func() { Exchange = previous })
	dialer := localDNSDialer(t)
	var hookCalls, upstreamCalls atomic.Int64
	var mode atomic.Int32
	Exchange = func(_ context.Context, q *dns.Msg) (*dns.Msg, error) {
		hookCalls.Add(1)
		switch mode.Load() {
		case 1:
			return nil, errors.New("proxy unavailable")
		case 2:
			return nil, nil
		}
		reply := new(dns.Msg).SetReply(q)
		reply.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET}, A: net.IPv4(198, 51, 100, 8)}}
		return reply, nil
	}
	handler := handlerWithLocalUpstream(t, dialer, &upstreamCalls)
	for _, network := range []string{"udp", "tcp"} {
		t.Run(network, func(t *testing.T) {
			address := serveLocalDNS(t, network, handler)
			client := &dns.Client{Net: network, Dialer: dialer, Timeout: 2 * time.Second}
			for _, tc := range []struct {
				name          string
				opcode, rcode int
				mode          int32
				hook          int64
				answers       int
			}{
				{"query", dns.OpcodeQuery, dns.RcodeSuccess, 0, 1, 1},
				{"notify", dns.OpcodeNotify, dns.RcodeRefused, 0, 0, 0},
				{"hook-error", dns.OpcodeQuery, dns.RcodeServerFailure, 1, 1, 0},
				{"hook-nil-answer", dns.OpcodeQuery, dns.RcodeServerFailure, 2, 1, 0},
			} {
				t.Run(tc.name, func(t *testing.T) {
					mode.Store(tc.mode)
					beforeHook, beforeUpstream := hookCalls.Load(), upstreamCalls.Load()
					q := new(dns.Msg).SetQuestion("example.invalid.", dns.TypeA)
					if tc.opcode == dns.OpcodeNotify {
						q.SetNotify("example.invalid.")
					}
					reply, _, err := client.Exchange(q, address)
					if err != nil {
						t.Fatal(err)
					}
					hookDelta, upstreamDelta := hookCalls.Load()-beforeHook, upstreamCalls.Load()-beforeUpstream
					t.Logf("opcode=%s hook=%d upstream=%d rcode=%s", dns.OpcodeToString[tc.opcode], hookDelta, upstreamDelta, dns.RcodeToString[reply.Rcode])
					if hookDelta != tc.hook || upstreamDelta != 0 || reply.Rcode != tc.rcode || len(reply.Answer) != tc.answers {
						t.Fatalf("unexpected resolver path or response: %+v", reply)
					}
					if tc.answers == 1 && reply.Answer[0].(*dns.A).A.String() != "198.51.100.8" {
						t.Fatal("static host replaced Exchange answer")
					}
				})
			}
		})
	}
}

func TestDNSWithoutExchangeKeepsNotifyForwarding(t *testing.T) {
	previous := Exchange
	Exchange = nil
	t.Cleanup(func() { Exchange = previous })
	dialer := localDNSDialer(t)
	var upstreamCalls atomic.Int64
	handler := handlerWithLocalUpstream(t, dialer, &upstreamCalls)
	for _, network := range []string{"udp", "tcp"} {
		t.Run(network, func(t *testing.T) {
			address := serveLocalDNS(t, network, handler)
			before := upstreamCalls.Load()
			client := &dns.Client{Net: network, Dialer: dialer, Timeout: 2 * time.Second}
			reply, _, err := client.Exchange(new(dns.Msg).SetNotify("example.invalid."), address)
			if err != nil {
				t.Fatal(err)
			}
			if reply.Rcode != dns.RcodeSuccess || upstreamCalls.Load()-before != 1 {
				t.Fatal("unconfigured legacy DNS path changed")
			}
		})
	}
}
