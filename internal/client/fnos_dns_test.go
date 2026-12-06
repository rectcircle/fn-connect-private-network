package client

import (
	"context"
	"net"
	"sync/atomic"
	"testing"

	"github.com/miekg/dns"
)

func TestFNOSDNSProviderFallbackAndCache(t *testing.T) {
	var first, second atomic.Int32
	listen := func(calls *atomic.Int32, fail bool) string {
		t.Helper()
		conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		server := &dns.Server{PacketConn: conn, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
			calls.Add(1)
			reply := new(dns.Msg).SetReply(q)
			switch {
			case fail:
				reply.Rcode = dns.RcodeNameError
			case q.Question[0].Qtype == dns.TypeA:
				reply.Answer = []dns.RR{&dns.A{
					Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
					A:   net.IPv4(43, 226, 56, 35),
				}}
			}
			_ = w.WriteMsg(reply)
		})}
		go func() { _ = server.ActivateAndServe() }()
		t.Cleanup(func() { _ = conn.Close() })
		return conn.LocalAddr().String()
	}
	primary, backup := listen(&first, true), listen(&second, false)
	r := fnosDNSResolver{servers: []string{primary, backup}, cache: make(map[string]fnosDNSAnswer)}
	var destination string
	dial := r.wrap(func(ctx context.Context, network, address string) (net.Conn, error) {
		if network == "udp" {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}
		destination = address
		return nil, nil
	})
	for range 2 {
		if _, err := dial(t.Context(), "tcp", "example.fnos.net:443"); err != nil || destination != "43.226.56.35:443" {
			t.Fatalf("destination=%q, err=%v", destination, err)
		}
	}
	if _, err := dial(t.Context(), "tcp", "nas.local:443"); err != nil || destination != "nas.local:443" {
		t.Fatalf("non-FN Connect destination=%q, err=%v", destination, err)
	}
	if first.Load() != 2 || second.Load() != 2 {
		t.Fatalf("queried primary %d and backup %d times", first.Load(), second.Load())
	}
	r.servers = []string{primary}
	if _, err := dial(t.Context(), "tcp", "unknown.fnos.net:443"); err != nil || destination != "unknown.fnos.net:443" {
		t.Fatalf("system fallback destination=%q, err=%v", destination, err)
	}
}
