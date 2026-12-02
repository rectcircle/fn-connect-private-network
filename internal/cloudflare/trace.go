package cloudflare

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Trace pins the address while retaining hostname verification. It never follows
// redirects or retains the trace response's client IP and other metadata.
func Trace(ctx context.Context, host, ip string) (string, error) {
	area, err := TraceArea(ctx, host, ip)
	return area.Colo, err
}

type Area struct {
	Colo    string
	Country string
}

// TraceArea returns only the edge code and coarse egress country/region.
func TraceArea(ctx context.Context, host, ip string, physical ...func(context.Context, string, string) (net.Conn, error)) (Area, error) {
	var transport *http.Transport
	if ip == "" {
		// An unpinned reference observes the network's ordinary Anycast route.
		transport = &http.Transport{DisableCompression: true}
		if len(physical) > 0 {
			transport.DialContext = physical[0]
		}
	} else {
		var err error
		transport, err = Transport(host, ip, physical...)
		if err != nil {
			return Area{}, err
		}
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+host+"/cdn-cgi/trace", nil)
	if err != nil {
		return Area{}, err
	}
	response, err := client.Do(req)
	if err != nil {
		return Area{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Area{}, &traceError{}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 8193))
	if err != nil {
		return Area{}, err
	}
	return parseTraceArea(body), nil
}

func parseTraceArea(body []byte) (area Area) {
	if len(body) > 8192 {
		return area
	}
	for _, line := range strings.Split(string(body), "\n") {
		key, value, _ := strings.Cut(line, "=")
		value = strings.TrimSpace(value)
		if strings.Trim(value, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
			continue
		}
		switch {
		case key == "colo" && len(value) == 3 && area.Colo == "":
			area.Colo = value
		case key == "loc" && len(value) == 2 && area.Country == "":
			area.Country = value
		}
	}
	return area
}

type traceError struct{}

func (*traceError) Error() string { return "Cloudflare trace unavailable" }

// HTTPSReachable verifies IPv6 transport independently of the optional trace
// endpoint's HTTP status or whether it returns a colo identifier.
func HTTPSReachable(ctx context.Context, host, ip string, physical ...func(context.Context, string, string) (net.Conn, error)) error {
	if len(physical) > 0 && physical[0] != nil {
		conn, err := physical[0](ctx, "tcp", net.JoinHostPort(ip, "443"))
		if err != nil {
			return err
		}
		defer conn.Close()
		secure := tls.Client(conn, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host})
		return secure.HandshakeContext(ctx)
	}
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: 4 * time.Second}, Config: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip, "443"))
	if err == nil {
		_ = conn.Close()
	}
	return err
}
