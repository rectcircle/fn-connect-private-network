package cloudflare

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"
)

type delayedDNS struct{ calls int }

func (r *delayedDNS) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	r.calls++
	if r.calls == 1 {
		return nil, &netDNSError{}
	}
	return []netip.Addr{netip.MustParseAddr("104.16.231.132")}, nil
}

type netDNSError struct{}

func (*netDNSError) Error() string { return "not propagated yet" }
func TestWaitCandidatesRetriesSameHostnameAfterPropagation(t *testing.T) {
	r := &delayedDNS{}
	updates := 0
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ips, err := WaitCandidates(ctx, r, "new.trycloudflare.com", "4", func() error { updates++; return nil })
	if err != nil || len(ips) != 1 || r.calls != 2 || updates != 2 {
		t.Fatal(ips, err, r.calls, updates)
	}
}
func TestWaitCandidatesCancellationStopsRetries(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	r := &delayedDNS{}
	_, err := WaitCandidates(ctx, r, "new.trycloudflare.com", "4", func() error { stop(); return nil })
	if !errors.Is(err, context.Canceled) || r.calls > 1 {
		t.Fatal(err, r.calls)
	}
}
