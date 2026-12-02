package cloudflare

import (
	"context"
	"errors"
	"github.com/miekg/dns"
	"net"
	"net/netip"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type lookupFunc func(context.Context, string, string) ([]netip.Addr, error)

func (f lookupFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return f(ctx, network, host)
}
func TestPreferredCFResolverUsesPrimaryBeforeSystemAndFallsBack(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{false: "primary", true: "fallback"}[failure], func(t *testing.T) {
			calls := []string{}
			address := netip.MustParseAddr("104.16.230.132")
			r := preferredResolver{primary: lookupFunc(func(_ context.Context, network, host string) ([]netip.Addr, error) {
				calls = append(calls, "1.1.1.1")
				if network != "ip4" || host != "test.trycloudflare.com" {
					t.Fatal(network, host)
				}
				if failure {
					return nil, errors.New("unreachable")
				}
				return []netip.Addr{address}, nil
			}), fallback: lookupFunc(func(context.Context, string, string) ([]netip.Addr, error) {
				calls = append(calls, "system")
				return []netip.Addr{address}, nil
			})}
			ips, err := r.LookupNetIP(t.Context(), "ip4", "test.trycloudflare.com")
			if err != nil || len(ips) != 1 || ips[0] != address {
				t.Fatal(ips, err)
			}
			want := []string{"1.1.1.1"}
			if failure {
				want = append(want, "system")
			}
			if !slices.Equal(calls, want) {
				t.Fatal(calls)
			}
		})
	}
}
func TestPreferredCFResolverBoundsPrimaryAndPreservesCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		systemCalls := 0
		r := preferredResolver{primary: lookupFunc(func(ctx context.Context, _, _ string) ([]netip.Addr, error) { <-ctx.Done(); return nil, ctx.Err() }), fallback: lookupFunc(func(context.Context, string, string) ([]netip.Addr, error) {
			systemCalls++
			return []netip.Addr{netip.MustParseAddr("104.16.230.132")}, nil
		})}
		start := time.Now()
		if _, err := r.LookupNetIP(t.Context(), "ip4", "test.trycloudflare.com"); err != nil || systemCalls != 1 || time.Since(start) != 2*time.Second {
			t.Fatal(err, systemCalls, time.Since(start))
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := r.LookupNetIP(ctx, "ip4", "test.trycloudflare.com"); !errors.Is(err, context.Canceled) || systemCalls != 1 {
			t.Fatal(err, systemCalls)
		}
	})
}
func TestPreferredCFResolverDoesNotTreatEmptyPrimaryAnswerAsSuccess(t *testing.T) {
	called := false
	r := preferredResolver{primary: lookupFunc(func(context.Context, string, string) ([]netip.Addr, error) { return nil, nil }), fallback: lookupFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		called = true
		return nil, errors.New("no DNS record")
	})}
	if _, err := r.LookupNetIP(t.Context(), "ip6", "test.trycloudflare.com"); err == nil || !called {
		t.Fatal(err, called)
	}
}

func TestCFResolverRetriesNXDOMAINOverRealTCPWire(t *testing.T) {
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		udp.Close()
		t.Fatal(err)
	}
	var udpCalls, tcpCalls atomic.Int32
	negative := &dns.Server{PacketConn: udp, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		udpCalls.Add(1)
		m := new(dns.Msg)
		m.SetReply(r)
		m.Rcode = dns.RcodeNameError
		_ = w.WriteMsg(m)
	})}
	positive := &dns.Server{Listener: tcp, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		tcpCalls.Add(1)
		m := new(dns.Msg)
		m.SetReply(r)
		m.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.ParseIP("104.16.231.132")}}
		_ = w.WriteMsg(m)
	})}
	go negative.ActivateAndServe()
	defer negative.Shutdown()
	go positive.ActivateAndServe()
	defer positive.Shutdown()
	udpResolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", udp.LocalAddr().String())
	}}
	tcpResolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", tcp.Addr().String())
	}}
	for _, system := range []bool{false, true} {
		t.Run(map[bool]string{false: "primary TCP", true: "system TCP"}[system], func(t *testing.T) {
			r := preferredResolver{primary: udpResolver, primaryTCP: tcpResolver, fallback: lookupFunc(func(context.Context, string, string) ([]netip.Addr, error) {
				t.Fatal("unnecessary system fallback")
				return nil, nil
			})}
			if system {
				r.primaryTCP = lookupFunc(func(context.Context, string, string) ([]netip.Addr, error) {
					return nil, errors.New("TCP 1.1.1.1 unavailable")
				})
				r.fallback = udpResolver
				r.fallbackTCP = tcpResolver
			}
			ips, err := r.LookupNetIP(t.Context(), "ip4", "wire-test.trycloudflare.com.")
			if err != nil || len(ips) != 1 || ips[0].String() != "104.16.231.132" {
				t.Fatal(ips, err)
			}
		})
	}
	if udpCalls.Load() < 2 || tcpCalls.Load() != 2 {
		t.Fatal("expected real UDP rejection and TCP recovery", udpCalls.Load(), tcpCalls.Load())
	}
}
