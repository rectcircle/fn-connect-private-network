package cloudflare

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"
)

// PreferredResolver is scoped to CF lookups. It never replaces net.DefaultResolver
// or changes OS DNS settings. Explicit Resolver injections remain authoritative.
var PreferredResolver Resolver = preferredResolver{
	primary:    cloudflareDNSResolver(false),
	primaryTCP: cloudflareDNSResolver(true),
	fallback:   net.DefaultResolver,
	fallbackTCP: &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _ string, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}},
}

func cloudflareDNSResolver(tcp bool) *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		if tcp {
			network = "tcp"
		}
		return (&net.Dialer{}).DialContext(ctx, network, "1.1.1.1:53")
	}}
}

type preferredResolver struct{ primary, primaryTCP, fallback, fallbackTCP Resolver }

// NXDOMAIN can be forged or filtered on a UDP path. Try an independent TCP
// exchange before treating absence as definitive. No resolver/address is changed
// globally; the fallback TCP dial follows the system's existing DNS addresses.
func (r preferredResolver) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	stages := []struct {
		name     string
		resolver Resolver
		budget   time.Duration
	}{
		{"1.1.1.1 DNS", r.primary, 2 * time.Second},
		{"1.1.1.1 DNS/TCP", r.primaryTCP, 1500 * time.Millisecond},
		{"system DNS", r.fallback, 3 * time.Second},
		{"system DNS/TCP", r.fallbackTCP, 3 * time.Second},
	}
	var failures []error
	for _, stage := range stages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if stage.resolver == nil {
			continue
		}
		attempt, stop := context.WithTimeout(ctx, stage.budget)
		ips, err := stage.resolver.LookupNetIP(attempt, network, host)
		stop()
		if err == nil && len(ips) > 0 {
			return ips, nil
		}
		if err == nil {
			err = errors.New("no usable DNS records")
		}
		failures = append(failures, fmt.Errorf("%s: %w", stage.name, err))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errors.Join(failures...)
}

// DialContext is used only by the NAS's CF provisioning transport. Hostnames and
// TLS SNI remain unchanged; the dial destination is selected by the shared resolver.
func DialContext(ctx context.Context, resolver Resolver, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if net.ParseIP(host) != nil {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	if resolver == nil {
		resolver = PreferredResolver
	}
	ips, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var failures []error
	for _, ip := range ips {
		attempt, stop := context.WithTimeout(ctx, 4*time.Second)
		conn, err := (&net.Dialer{}).DialContext(attempt, network, net.JoinHostPort(ip.String(), port))
		stop()
		if err == nil {
			return conn, nil
		}
		failures = append(failures, err)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if len(failures) == 0 {
		return nil, errors.New("CF DNS returned no addresses")
	}
	return nil, errors.Join(failures...)
}
