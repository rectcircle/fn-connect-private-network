package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"golang.org/x/net/quic"
)

type cloudflareLaunch struct {
	Executable   string
	QuickService string
	Port         uint16
}
type cfTestTunnel struct {
	Status model.CloudflareStatus
	Close  func()
}

func cfRateLimited(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "429") || strings.Contains(message, "1015") || strings.Contains(message, "rate limit")
}

// Probe handshakes only: no public-address classification and no tunnel allocation.
func probeCFEndpoint(ctx context.Context, ip, protocol string) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	address := net.JoinHostPort(ip, "7844")
	if protocol == "quic" {
		endpoint, err := quic.Listen("udp", "", nil)
		if err != nil {
			return err
		}
		defer func() {
			closeCtx, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			_ = endpoint.Close(closeCtx)
		}()
		conn, err := endpoint.Dial(ctx, "udp", address, &quic.Config{TLSConfig: cf.ProbeTLSConfig("quic")})
		if err == nil {
			conn.Abort(nil)
		}
		return err
	}
	dialer := tls.Dialer{NetDialer: &net.Dialer{}, Config: cf.ProbeTLSConfig("http2")}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err == nil {
		_ = conn.Close()
	}
	return err
}

// Each candidate gets one isolated connector, held for the whole experiment.
// It never changes the production tunnel, retries provisioning, or publishes a test URL.
func (s *HTTPServer) startCFTestTunnel(ctx context.Context, settings model.CloudflareSettings) (cfTestTunnel, error) {
	launch := s.cfLaunch.Load()
	if launch == nil {
		return cfTestTunnel{}, errors.New("Cloudflare runner is not ready")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return cfTestTunnel{}, err
	}
	address := listener.Addr().String()
	listener.Close()
	child, cancel := context.WithCancel(ctx)
	args, err := s.cfCommandArgs(child, settings, *launch, address, true)
	if err != nil {
		cancel()
		return cfTestTunnel{}, err
	}
	command := exec.CommandContext(child, launch.Executable, args...)
	configureCloudflaredProcess(command)
	output, err := command.StderrPipe()
	if err != nil {
		cancel()
		return cfTestTunnel{}, err
	}
	command.Stdout = command.Stderr
	if err = command.Start(); err != nil {
		cancel()
		output.Close()
		return cfTestTunnel{}, err
	}
	var mu sync.Mutex
	var diagnostic string
	status := model.CloudflareStatus{Enabled: true, Protocol: settings.Protocol, IPVersion: settings.IPVersion}
	drained := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		defer close(drained)
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 4096), 256<<10)
		for scanner.Scan() {
			var row struct {
				Message  string `json:"message"`
				Error    string `json:"error"`
				IP       string `json:"ip"`
				Protocol string `json:"protocol"`
				Location string `json:"location"`
			}
			mu.Lock()
			if json.Unmarshal(scanner.Bytes(), &row) == nil {
				if row.Error != "" || cfRateLimited(row.Message) {
					diagnostic = model.SafeText(row.Message + " " + row.Error)
				}
				if strings.Contains(row.Message, "Registered tunnel connection") {
					status.EdgeIP = row.IP
					status.Protocol = row.Protocol
					if row.Location != "" {
						status.EdgeLocations = []string{row.Location}
					}
				}
			} else if diagnostic == "" || cfRateLimited(scanner.Text()) {
				diagnostic = model.SafeText(scanner.Text())
			}
			mu.Unlock()
		}
		_, _ = io.Copy(io.Discard, output)
	}()
	go func() { <-drained; err := command.Wait(); done <- err; close(done) }()
	var once sync.Once
	cleanup := func() { once.Do(func() { cancel(); <-done }) }
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	ready, stop := context.WithTimeout(ctx, 35*time.Second)
	defer stop()
	for {
		mu.Lock()
		current := status
		detail := diagnostic
		mu.Unlock()
		if cfRateLimited(detail) {
			cleanup()
			s.cfCooldown.Store(time.Now().Add(5 * time.Minute).Unix())
			return cfTestTunnel{}, errors.New("Cloudflare 创建频控：已停止测试，请至少五分钟后重试。")
		}
		select {
		case err := <-done:
			cancel()
			// Wait drains stderr before notifying done. Read the final diagnostic
			// now; the earlier snapshot may predate a fast provisioning failure.
			mu.Lock()
			detail = diagnostic
			mu.Unlock()
			if cfRateLimited(detail) {
				s.cfCooldown.Store(time.Now().Add(5 * time.Minute).Unix())
				return cfTestTunnel{}, errors.New("Cloudflare 创建频控：已停止测试，请至少五分钟后重试。")
			}
			if err == nil {
				err = errors.New("connector exited")
			}
			return cfTestTunnel{}, fmt.Errorf("%w: %s", err, detail)
		default:
		}
		if current.EdgeIP == settings.EdgeIP && current.Protocol == settings.Protocol {
			if relay, err := readQuickTunnel(ready, client, address); err == nil {
				current.RelayURL = relay
				current.State = "ready"
				return cfTestTunnel{Status: current, Close: cleanup}, nil
			}
		}
		select {
		case <-ready.Done():
			cleanup()
			return cfTestTunnel{}, fmt.Errorf("prepare test tunnel: %w (%s)", ready.Err(), detail)
		case <-ticker.C:
		}
	}
}
