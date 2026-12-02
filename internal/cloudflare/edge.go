// Package cloudflare implements DNS-scoped edge selection and authenticated
// measurements shared by the NAS and client daemon.
package cloudflare

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type Resolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

func Candidates(ctx context.Context, r Resolver, host, family string) ([]string, error) {
	if r == nil {
		r = PreferredResolver
	}
	network := "ip"
	if family == "4" {
		network = "ip4"
	}
	if family == "6" {
		network = "ip6"
	}
	if family != "4" && family != "6" && family != "auto" {
		return nil, errors.New("invalid IP version")
	}
	ips, err := r.LookupNetIP(ctx, network, host)
	if err != nil {
		return nil, model.WrapError(model.ErrorUnavailable, "Cloudflare 域名暂时无法解析，请稍后刷新。", true, err)
	}
	out := []string{}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		if family == "4" && !ip.Is4() || family == "6" && !ip.Is6() {
			continue
		}
		out = append(out, ip.String())
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		return nil, errors.New("DNS returned no usable edge addresses")
	}
	return out, nil
}

// Both connector protocols discover the same edge IP pools. TLS SNI names
// h2.cftunnel.com/quic.cftunnel.com are not DNS discovery records.
func ConnectorHost(protocol string) string { return "region1.v2.argotunnel.com" }
func ConnectorCandidates(ctx context.Context, r Resolver, family string) ([]string, error) {
	first, e1 := Candidates(ctx, r, "region1.v2.argotunnel.com", family)
	second, e2 := Candidates(ctx, r, "region2.v2.argotunnel.com", family)
	ips := append(first, second...)
	slices.Sort(ips)
	ips = slices.Compact(ips)
	if len(ips) == 0 {
		return nil, errors.Join(e1, e2)
	}
	return ips, nil
}

func Origin(relay string) (string, error) {
	if err := model.ValidateCloudflareRelayURL(relay); err != nil {
		return "", err
	}
	u, _ := url.Parse(relay)
	return "https://" + u.Host, nil
}

// Transport pins the destination while retaining the hostname, SNI and normal
// TLS validation. No system proxy or cross-host redirect can change the path.
func Transport(host, ip string, physical ...func(context.Context, string, string) (net.Conn, error)) (*http.Transport, error) {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return nil, err
	}
	return &http.Transport{Proxy: nil, DisableCompression: true, ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		h, p, e := net.SplitHostPort(address)
		if e != nil || h != host {
			return nil, errors.New("unexpected Cloudflare measurement host")
		}
		dial := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
		if len(physical) > 0 && physical[0] != nil {
			dial = physical[0]
		}
		return dial(ctx, "tcp", net.JoinHostPort(a.String(), p))
	}}, nil
}

type Sample struct {
	Location  string  `json:"location,omitempty"`
	IP        string  `json:"ip"`
	Protocol  string  `json:"protocol,omitempty"`
	TunnelIP  string  `json:"tunnelIP,omitempty"`
	Bytes     int64   `json:"bytes"`
	ElapsedMS int64   `json:"elapsedMs"`
	Mbps      float64 `json:"mbps"`
	Complete  bool    `json:"complete"`
	Error     string  `json:"error,omitempty"`
}

// SelectSingle accepts one complete sample per candidate.
func SelectSingle(samples []Sample, current string) (string, float64, error) {
	return selectSamples(samples, current, 1)
}

func selectSamples(samples []Sample, current string, minimum int) (string, float64, error) {
	groups := map[string][]float64{}
	failed := map[string]bool{}
	for _, s := range samples {
		if s.Complete && s.Mbps > 0 {
			groups[s.IP] = append(groups[s.IP], s.Mbps)
		} else {
			failed[s.IP] = true
		}
	}
	best := ""
	rate := 0.0
	means := map[string]float64{}
	keys := []string{}
	for k := range groups {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, ip := range keys {
		rs := groups[ip]
		if len(rs) < minimum || failed[ip] {
			continue
		}
		sum := 0.0
		for _, r := range rs {
			sum += r
		}
		mean := sum / float64(len(rs))
		means[ip] = mean
		if mean > rate {
			best, rate = ip, mean
		}
	}
	if best == "" {
		return "", 0, errors.New("no candidate has enough complete samples")
	}
	if r := means[current]; r > 0 && r >= rate*.95 {
		return current, r, nil
	}
	return best, rate, nil
}

// CandidateSubset keeps the existing edge in a finite test and includes both
// families when available, rather than exhausting the budget on sorted IPv4s.
func CandidateSubset(ips []string, current string, limit int) []string {
	result := []string{}
	if limit <= 0 {
		return result
	}
	if current != "" && slices.Contains(ips, current) {
		result = append(result, current)
	}
	v4, v6 := []string{}, []string{}
	for _, ip := range ips {
		if ip == current {
			continue
		}
		a, err := netip.ParseAddr(ip)
		if err != nil {
			continue
		}
		if a.Is4() {
			v4 = append(v4, ip)
		} else {
			v6 = append(v6, ip)
		}
	}
	for i := 0; len(result) < limit && (i < len(v4) || i < len(v6)); i++ {
		if i < len(v4) {
			result = append(result, v4[i])
		}
		if i < len(v6) && len(result) < limit {
			result = append(result, v6[i])
		}
	}
	return result
}
