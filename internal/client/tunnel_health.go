package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// A remote tunnel can cross mobile radio and routed networks. Keep its health
// budget separate from the short physical-LAN selection probe.
const tunnelHealthProbeTimeout = 3 * time.Second
const tunnelHealthFailureThreshold = 2

// Check the existing authenticated NAS endpoint through the tunnel, rather than
// treating the age of a WireGuard key exchange as a connectivity test.
func (m *Manager) tunnelHealthError(ctx context.Context, config *LocalConfig) error {
	configuration := clonePrivateAPIConfiguration(m.privateAPIConfig)
	if configuration == nil {
		// An unavailable legacy/private API must not add a server requirement.
		return nil
	}
	// Only probe destinations installed in the tunnel; LAN-overlap exclusions
	// must not turn into false failures or successful physical-LAN probes.
	if m.lastPlan != nil {
		endpoints := configuration.Endpoints[:0]
		for _, endpoint := range configuration.Endpoints {
			host, _, _ := net.SplitHostPort(endpoint)
			ip, err := netip.ParseAddr(host)
			if err != nil {
				continue
			}
			for _, route := range m.lastPlan.AllowedIPs {
				prefix, err := netip.ParsePrefix(route)
				if err == nil && prefix.Contains(ip) {
					endpoints = append(endpoints, endpoint)
					break
				}
			}
		}
		configuration.Endpoints = endpoints
		if len(endpoints) == 0 {
			return nil
		}
	}
	client := m.dnsHTTPClient // iOS supplies its provider-owned tunnel transport.
	if client == nil {
		transport, err := tunnelHTTPTransport(config.Configuration.ClientAddress)
		if err != nil {
			return err
		}
		defer transport.CloseIdleConnections()
		client = &http.Client{Transport: transport}
	}
	cloned := *client
	cloned.Jar = nil
	cloned.Timeout = tunnelHealthProbeTimeout
	cloned.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	probe := SystemLocalProbe{HTTPClient: &cloned}
	var failure error
	for attempt := 0; attempt < localProbeHealthChecks; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(localProbeHealthRetryInterval):
			}
		}
		check, cancel := context.WithTimeout(ctx, tunnelHealthProbeTimeout)
		ok, err := probe.Reachable(check, *configuration, config.DeviceID, NetworkSnapshot{})
		cancel()
		if ok || isAdmissionFailure(err) {
			return err
		}
		failure = err
	}
	if failure == nil {
		failure = errors.New("NAS tunnel probe failed")
	}
	return model.WithOperation(model.NormalizeError(failure, model.ErrorUnavailable, "NAS tunnel probe failed", true), "tunnel_probe")
}

// Use the installed VPN routes for both health checks and speed measurements.
// Binding the assigned source prevents a successful physical-LAN bypass;
// no platform network enumeration or protected physical socket is required.
func tunnelHTTPTransport(clientAddress string) (*http.Transport, error) {
	address, err := netip.ParsePrefix(clientAddress)
	if err != nil {
		return nil, err
	}
	return &http.Transport{DialContext: (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IP(address.Addr().AsSlice())}, Timeout: tunnelHealthProbeTimeout}).DialContext}, nil
}

// A bounded grace for meaningful authenticated receive progress. Keepalives,
// sending into a dead path and unauthenticated WSS bytes are not sufficient.
const tunnelTrafficGrace = 15 * time.Second
const tunnelTrafficMinimum = 1024

type tunnelTrafficEvidence struct {
	interfaceName string
	port          uint16
	received      uint64
	lastProgress  time.Time
}

func (e *tunnelTrafficEvidence) observe(s model.ClientPrivilegedStatus, now time.Time) bool {
	if !s.Active || s.Degraded || e.interfaceName != s.Interface || e.port != s.ListenPort || s.ReceiveBytes < e.received {
		*e = tunnelTrafficEvidence{interfaceName: s.Interface, port: s.ListenPort, received: s.ReceiveBytes}
		return false
	}
	delta := s.ReceiveBytes - e.received
	e.received = s.ReceiveBytes
	if delta >= tunnelTrafficMinimum {
		e.lastProgress = now
	}
	return !e.lastProgress.IsZero() && now.Sub(e.lastProgress) < tunnelTrafficGrace
}
