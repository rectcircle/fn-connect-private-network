package client

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/sync/singleflight"

	"github.com/rectcircle/fn-connect-private-network/internal/logging"
)

type fnosDialFunc func(context.Context, string, string) (net.Conn, error)

var fnosPublicDNS = fnosDNSResolver{
	servers: []string{"223.5.5.5:53", "119.29.29.29:53"},
	cache:   make(map[string]fnosDNSAnswer),
}

type fnosDNSAnswer struct {
	addresses []netip.Addr
	server    string
	expires   time.Time
}

type fnosDNSResolver struct {
	servers []string
	mu      sync.Mutex
	cache   map[string]fnosDNSAnswer
	pending singleflight.Group
}

func (r *fnosDNSResolver) wrap(dial fnosDialFunc) fnosDialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if err != nil || !isFNOSTrustHost(host) {
			return dial(ctx, network, address)
		}
		answer := r.resolve(ctx, dial, host)
		publicDial, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		for _, ip := range answer.addresses {
			if (network == "tcp4" && !ip.Is4()) || (network == "tcp6" && !ip.Is6()) {
				continue
			}
			attempt, cancel := context.WithTimeout(publicDial, 1500*time.Millisecond)
			conn, err := dial(attempt, network, net.JoinHostPort(ip.String(), port))
			cancel()
			if err == nil {
				logging.FromContext(ctx, nil).Debug("FN Connect DNS route selected", "resolver", answer.server)
				return conn, nil
			}
		}
		stop()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		logging.FromContext(ctx, nil).Debug("FN Connect DNS route selected", "resolver", "system")
		return dial(ctx, network, address)
	}
}

func (r *fnosDNSResolver) resolve(ctx context.Context, dial fnosDialFunc, host string) fnosDNSAnswer {
	result := r.pending.DoChan(host, func() (any, error) {
		r.mu.Lock()
		cached := r.cache[host]
		r.mu.Unlock()
		if time.Now().Before(cached.expires) {
			return cached, nil
		}
		// One caller canceling must not abort the shared lookup.
		for _, server := range r.servers {
			query, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			answer := queryFNOSDNS(query, dial, server, host)
			cancel()
			if len(answer.addresses) == 0 {
				continue
			}
			if time.Now().Before(answer.expires) {
				r.mu.Lock()
				if len(r.cache) >= 128 {
					clear(r.cache)
				}
				r.cache[host] = answer
				r.mu.Unlock()
			}
			return answer, nil
		}
		return fnosDNSAnswer{}, nil
	})
	select {
	case <-ctx.Done():
		return fnosDNSAnswer{}
	case response := <-result:
		return response.Val.(fnosDNSAnswer)
	}
}

func queryFNOSDNS(ctx context.Context, dial fnosDialFunc, server, host string) fnosDNSAnswer {
	type familyAnswer struct {
		addresses []netip.Addr
		ttl       uint32
	}
	query := func(qtype uint16) familyAnswer {
		connection, err := dial(ctx, "udp", server)
		if err != nil {
			return familyAnswer{}
		}
		defer connection.Close()
		request := new(dns.Msg)
		request.SetQuestion(dns.Fqdn(host), qtype)
		response, _, err := (&dns.Client{}).ExchangeWithConnContext(ctx, request, &dns.Conn{Conn: connection})
		if err != nil || !response.Response || response.Truncated || response.Rcode != dns.RcodeSuccess ||
			len(response.Question) != 1 || response.Question[0] != request.Question[0] {
			return familyAnswer{}
		}
		addresses, ttl := fnosDNSAddresses(response.Answer, request.Question[0])
		return familyAnswer{addresses, ttl}
	}
	ipv6 := make(chan familyAnswer, 1)
	go func() { ipv6 <- query(dns.TypeAAAA) }()
	answer := fnosDNSAnswer{server: server}
	ttl := uint32(300)
	for _, family := range []familyAnswer{query(dns.TypeA), <-ipv6} {
		if len(family.addresses) != 0 {
			answer.addresses = append(answer.addresses, family.addresses...)
			ttl = min(ttl, family.ttl)
		}
	}
	answer.expires = time.Now().Add(time.Duration(ttl) * time.Second)
	return answer
}

func fnosDNSAddresses(records []dns.RR, question dns.Question) ([]netip.Addr, uint32) {
	name := question.Name
	ttl := uint32(300)
	var addresses []netip.Addr
	for range len(records) {
		var alias *dns.CNAME
		for _, rr := range records {
			header := rr.Header()
			if header.Class != dns.ClassINET || !strings.EqualFold(header.Name, name) {
				continue
			}
			var ip netip.Addr
			switch record := rr.(type) {
			case *dns.CNAME:
				alias = record
			case *dns.A:
				if question.Qtype == dns.TypeA {
					ip, _ = netip.AddrFromSlice(record.A)
				}
			case *dns.AAAA:
				if question.Qtype == dns.TypeAAAA {
					ip, _ = netip.AddrFromSlice(record.AAAA)
				}
			}
			ip = ip.Unmap()
			if ip.IsGlobalUnicast() && !ip.IsPrivate() && !slices.Contains(addresses, ip) {
				addresses = append(addresses, ip)
				ttl = min(ttl, header.Ttl)
			}
		}
		if len(addresses) != 0 || alias == nil {
			break
		}
		name = alias.Target
		ttl = min(ttl, alias.Hdr.Ttl)
	}
	return addresses, ttl
}
