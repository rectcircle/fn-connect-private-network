package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// The pinned official CLI has no resolver option for Quick Tunnel provisioning.
// A loopback-only forwarding endpoint lets it keep using its official protocol
// while upstream HTTPS uses our CF-specific resolver (including TLS validation).
// Only the public provisioning operation is exposed; there are no user tokens.
func (s *Service) cfProvisioning(ctx context.Context) (string, func(), error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	transport := &http.Transport{Proxy: nil, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 15 * time.Second, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return cf.DialContext(ctx, s.cfResolver, network, address)
	}}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: time.Minute, Handler: s.cfProvisionHandler(transport)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Warn("CF provisioning endpoint stopped", "error", err)
		}
	}()
	stop := func() { server.Close(); transport.CloseIdleConnections(); <-done }
	return "http://" + listener.Addr().String(), stop, nil
}

// Resolve discovery in our process, then pass literal destinations to the CLI.
// --no-prechecks avoids duplicate system-DNS discovery; actual CLI registration
// and our TLS/QUIC probes still verify connectivity. Never persist a random IP.
func (s *Service) cfCommandArgs(ctx context.Context, settings model.CloudflareSettings, launch cloudflareLaunch, metrics string, strictFamily ...bool) ([]string, error) {
	// Keep the persisted IPv6 preference and pinned IPv6 address untouched.
	if (len(strictFamily) == 0 || !strictFamily[0]) && settings.IPVersion == "6" && !s.cfIPv6Reachable(ctx, settings) {
		settings.IPVersion = "4"
		settings.EdgeIP = ""
	}
	args := cloudflaredArguments(settings, metrics, launch.Port)
	if settings.EdgeIP == "" {
		ips, err := cf.ConnectorCandidates(ctx, s.cfResolver, settings.IPVersion)
		if err != nil {
			return nil, err
		}
		for _, ip := range shuffled(ips) {
			args = append(args, "--edge", net.JoinHostPort(ip, strconv.Itoa(7844)))
		}
	}
	args = append(args, "--no-prechecks")
	if launch.QuickService != "" {
		args = append(args, "--quick-service", launch.QuickService)
	}
	return args, nil
}

func (s *Service) cfProvisionHandler(transport http.RoundTripper) http.Handler {
	upstream, _ := url.Parse("https://api.trycloudflare.com")
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	proxy.Transport = transport
	director := proxy.Director
	proxy.Director = func(r *http.Request) { director(r); r.Host = upstream.Host }
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		s.logger.Warn("CF provisioning request failed", "error", model.SafeText(err.Error()))
		http.Error(w, "CF provisioning unavailable", http.StatusBadGateway)
	}
	proxy.ModifyResponse = func(r *http.Response) error {
		if r.StatusCode == http.StatusTooManyRequests {
			s.cfCooldown.Store(time.Now().Add(5 * time.Minute).Unix())
		}
		return nil
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/tunnel" || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		if time.Now().Unix() < s.cfCooldown.Load() {
			http.Error(w, "CF provisioning rate limited", http.StatusTooManyRequests)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		proxy.ServeHTTP(w, r)
	})
}

func (s *Service) cfIPv6Reachable(ctx context.Context, settings model.CloudflareSettings) bool {
	check, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	ips := []string{settings.EdgeIP}
	if settings.EdgeIP == "" {
		ips, _ = cf.ConnectorCandidates(check, s.cfResolver, "6")
	}
	for _, ip := range ips {
		protocol := settings.Protocol
		if protocol == "auto" {
			protocol = "http2"
		}
		if probeCFEndpoint(check, ip, protocol) == nil {
			return true
		}
		if settings.Protocol == "auto" && probeCFEndpoint(check, ip, "quic") == nil {
			return true
		}
		if check.Err() != nil {
			break
		}
	}
	return false
}
