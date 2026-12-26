package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func cloneCloudflare(value model.CloudflareStatus) model.CloudflareStatus {
	value.EdgeLocations = slices.Clone(value.EdgeLocations)
	if value.LastError != nil {
		copy := *value.LastError
		value.LastError = &copy
	}
	return value
}
func (s *Service) publishCloudflare(status model.CloudflareStatus) {
	s.operation.Lock()
	defer s.operation.Unlock()
	view := s.snapshot()
	if valueCursor(view.cloudflare) == valueCursor(status) {
		return
	}
	view.cloudflare = cloneCloudflare(status)
	s.publish(view)
}

// ActivateCloudflare records demand, not a client lease. Once requested the
// process remains running until explicitly disabled or the server stops.
func (s *Service) ActivateCloudflare(deviceID string) (model.ClientConfiguration, error) {
	s.operation.Lock()
	defer s.operation.Unlock()
	configuration, err := s.clientConfiguration(deviceID)
	if err != nil {
		return model.ClientConfiguration{}, err
	}
	if !s.Snapshot().Settings.Cloudflare.Enabled {
		return model.ClientConfiguration{}, model.NewError(model.ErrorFailedPrecondition, "NAS 未启用 Cloudflare 隧道", false)
	}
	s.cloudflareRequested.Store(true)
	if configuration.Cloudflare.State == "idle" {
		view := s.snapshot()
		view.cloudflare = model.CloudflareStatus{Enabled: true, State: "starting"}
		s.publish(view)
		configuration.Cloudflare = cloneCloudflare(view.cloudflare)
	}
	return configuration, nil
}

// RunCloudflare owns one process for this NAS. Only runtime discovery metadata
// is published; it is not saved in state.json. No client can create tunnels.
func (s *Service) RunCloudflare(ctx context.Context, executable string, originPort uint16, originError ...error) {
	quickService, closeProvisioning, provisionErr := s.cfProvisioning(ctx)
	if provisionErr != nil {
		s.publishCloudflare(model.CloudflareStatus{State: "failed", LastError: model.PublicError(provisionErr)})
		return
	}
	defer closeProvisioning()
	launch := cloudflareLaunch{Executable: executable, Port: originPort, QuickService: quickService}
	s.cfLaunch.Store(&launch)
	var process *exec.Cmd
	var stop context.CancelFunc
	var done chan error
	var address, instance, version string
	var runningSettings model.CloudflareSettings
	var nextEdgeCheck time.Time
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(executable), "manifest.json")); err == nil {
		var manifest struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &manifest) == nil {
			version = manifest.Version
		}
	}
	var retryAt time.Time
	backoff := time.Second
	started := time.Time{}
	unreadySince := time.Time{}
	unreadyThreshold := s.cfUnreadyTimeout
	if unreadyThreshold <= 0 {
		unreadyThreshold = 3 * time.Minute
	}
	pollInterval := s.cfPollInterval
	if pollInterval <= 0 {
		pollInterval = time.Second
	}
	status := model.CloudflareStatus{State: "disabled"}
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	var logMu sync.Mutex
	var locations []string
	var actualEdge, actualProtocol string
	var diagnostic string
	terminate := func() {
		unreadySince = time.Time{}
		if process != nil {
			stop()
			<-done
			process = nil
			done = nil
		}
	}
	defer func() { s.publishCloudflare(model.CloudflareStatus{State: "disabled"}); terminate() }()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		settings := s.cfRuntimeSettings()
		if s.cfIPv6Recheck.Swap(false) && process != nil && settings.IPVersion == "6" {
			s.publishCloudflare(model.CloudflareStatus{Enabled: settings.Enabled, State: "starting"})
			terminate()
			retryAt = time.Time{}
		}
		if settings.EdgeMode == "auto" && settings.EdgeIP != "" && s.cfOverride.Load() == nil && !time.Now().Before(nextEdgeCheck) {
			nextEdgeCheck = time.Now().Add(30 * time.Second)
			check, stop := context.WithTimeout(ctx, 5*time.Second)
			ips, err := cf.ConnectorCandidates(check, s.cfResolver, settings.IPVersion)
			stop()
			if err == nil && !slices.Contains(ips, settings.EdgeIP) {
				s.operation.Lock()
				current := s.Snapshot()
				if current.Settings.Cloudflare.WithDefaults() == settings && s.cfOverride.Load() == nil && !s.cfOptimizing.Load() {
					current.Settings.Cloudflare.EdgeIP = ips[0]
					committed, saveErr := s.store.save(current)
					if committed {
						view := s.snapshot()
						view.state = current
						s.publish(view)
						settings = current.Settings.Cloudflare.WithDefaults()
					}
					if saveErr != nil {
						s.logger.Warn("refresh automatic Cloudflare edge", "error", saveErr)
					}
				}
				s.operation.Unlock()
			}
		}
		enabled := settings.Enabled
		if process != nil && settings != runningSettings && sameCFConnector(settings, runningSettings) {
			runningSettings = settings
			copy := settings
			s.cfRunning.Store(&copy)
		}
		if process != nil && settings != runningSettings {
			// Revoke the old address before replacing the connector. Demand survives.
			s.publishCloudflare(model.CloudflareStatus{Enabled: enabled, State: "starting"})
			terminate()
			retryAt = time.Time{}
			backoff = time.Second
		}
		if enabled && !s.cloudflareRequested.Load() {
			status = model.CloudflareStatus{Enabled: true, State: "idle"}
			s.publishCloudflare(status)
			terminate()
		} else if enabled && len(originError) > 0 && originError[0] != nil {
			status = model.CloudflareStatus{Enabled: true, State: "failed", LastError: model.PublicError(originError[0])}
			s.publishCloudflare(status)
		} else if !enabled {
			// Revoke the old endpoint before terminating its process.
			status = model.CloudflareStatus{State: "disabled"}
			s.publishCloudflare(status)
			terminate()
			retryAt = time.Time{}
			backoff = time.Second
		} else if process == nil && !time.Now().Before(retryAt) && time.Now().Unix() >= s.cfCooldown.Load() {
			if _, ok := s.network.(policyNetwork); ok {
				policy, err := s.applyCloudflarePolicy(ctx, settings, false)
				if err != nil {
					s.publishCloudflare(model.CloudflareStatus{Enabled: true, State: "failed", TCP: model.CloudflareTCPStatus{Algorithm: settings.TCP.Algorithm, State: "unavailable", Error: err.Error()}, LastError: model.PublicError(err)})
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
					continue
				}
				_ = policy
			}
			runningSettings = settings
			runningCopy := settings
			s.cfRunning.Store(&runningCopy)
			instance, _ = newID()
			status = model.CloudflareStatus{Enabled: true, State: "starting", InstanceID: instance}
			s.publishCloudflare(status)
			// Reserve a loopback metrics port; CLI startup failure simply retries.
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err == nil {
				address = listener.Addr().String()
				listener.Close()
			}
			if err == nil {
				childCtx, cancel := context.WithCancel(ctx)
				stop = cancel
				args, argsErr := s.cfCommandArgs(childCtx, settings, launch, address)
				if argsErr != nil {
					cancel()
					status.State = "failed"
					status.LastError = model.PublicError(argsErr)
					s.publishCloudflare(status)
					retryAt = time.Now().Add(backoff)
					backoff = min(backoff*2, 30*time.Second)
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
					continue
				}
				process = exec.CommandContext(childCtx, executable, args...)
				configureCloudflaredProcess(process)
				var output io.ReadCloser
				output, err = process.StderrPipe()
				if err == nil {
					process.Stdout = process.Stderr
					err = process.Start()
				}
				if err == nil {
					started = time.Now()
					unreadySince = time.Time{}
					done = make(chan error, 1)
					logMu.Lock()
					locations = nil
					actualEdge = ""
					actualProtocol = ""
					diagnostic = ""
					logMu.Unlock()
					// Keep stderr drained and bounded; never parse log text as a URL source.
					drained := make(chan struct{})
					go func(reader io.ReadCloser) {
						defer close(drained)
						defer reader.Close()
						scanner := bufio.NewScanner(reader)
						scanner.Buffer(make([]byte, 4096), 256<<10)
						for scanner.Scan() {
							var row struct {
								Location string `json:"location"`
								IP       string `json:"ip"`
								Protocol string `json:"protocol"`
								Level    string `json:"level"`
								Message  string `json:"message"`
								Failure  string `json:"error"`
								Version  string `json:"version"`
							}
							if json.Unmarshal(scanner.Bytes(), &row) != nil {
								// CLI argument/startup errors can be plain text even with JSON output.
								line := model.SafeText(strings.TrimSpace(scanner.Text()))
								logMu.Lock()
								if (diagnostic == "" || cfRateLimited(line)) && line != "" {
									diagnostic = line
								}
								logMu.Unlock()
								continue
							}
							if row.Level == "error" || row.Level == "fatal" ||
								(row.Level == "warn" && row.Failure != "" && (strings.Contains(strings.ToLower(row.Message), "edge") || strings.Contains(strings.ToLower(row.Message), "tunnel"))) {
								logMu.Lock()
								diagnostic = model.SafeText(row.Message + " " + row.Failure)
								logMu.Unlock()
							}
							if row.Level == "error" || row.Level == "warn" || row.Level == "fatal" {
								s.logger.Warn("cloudflared diagnostic", "message", model.SafeText(row.Message), "error", model.SafeText(row.Failure))
							}
							if row.IP != "" {
								if ip, parseErr := netip.ParseAddr(row.IP); parseErr == nil && ip.IsGlobalUnicast() {
									logMu.Lock()
									actualEdge = ip.String()
									actualProtocol = row.Protocol
									logMu.Unlock()
								}
							}
							if row.Location != "" {
								logMu.Lock()
								if len(locations) < 8 && !slices.Contains(locations, row.Location) {
									locations = append(locations, row.Location)
								}
								logMu.Unlock()
							}
						}
						_, _ = io.Copy(io.Discard, reader)
					}(output)
					go func(command *exec.Cmd, result chan error) { <-drained; err := command.Wait(); result <- err }(process, done)
				} else {
					cancel()
					if output != nil {
						output.Close()
					}
					process = nil
				}
			}
			if err != nil {
				status.State = "failed"
				status.LastError = model.PublicError(fmt.Errorf("start cloudflared: %w", err))
				s.publishCloudflare(status)
				retryAt = time.Now().Add(backoff)
				backoff = min(backoff*2, 30*time.Second)
			}
		}
		if process != nil {
			select {
			case err := <-done:
				stop()
				process = nil
				done = nil
				if err == nil {
					err = errors.New("cloudflared exited")
				}
				logMu.Lock()
				detail := diagnostic
				logMu.Unlock()
				if cfRateLimited(detail) {
					s.cfCooldown.Store(time.Now().Add(5 * time.Minute).Unix())
				}
				if detail != "" {
					err = fmt.Errorf("%w: %s", err, detail)
				}
				failure := model.WrapError(model.ErrorUnavailable, "Cloudflare 隧道启动失败", true, err)
				s.logger.Error("cloudflared exited", "error", model.SafeText(err.Error()))
				status = model.CloudflareStatus{Enabled: true, State: "failed", InstanceID: instance, LastError: model.PublicError(failure)}
				s.publishCloudflare(status)
				retryAt = time.Now().Add(backoff)
				backoff = min(backoff*2, 30*time.Second)
			default:
				endpoint, err := readQuickTunnel(ctx, client, address)
				status = model.CloudflareStatus{Enabled: true, State: "reconnecting", InstanceID: instance, Version: version}
				logMu.Lock()
				status.Protocol = actualProtocol
				status.EdgeIP = actualEdge
				logMu.Unlock()
				if ip, err := netip.ParseAddr(status.EdgeIP); err == nil {
					if ip.Is4() {
						status.IPVersion = "4"
					} else {
						status.IPVersion = "6"
					}
				}
				if _, ok := s.network.(policyNetwork); ok {
					tcp, policyErr := s.applyCloudflarePolicy(ctx, settings, false)
					status.TCP = tcp
					if policyErr != nil {
						status.State = "failed"
						status.LastError = model.PublicError(policyErr)
						err = policyErr
					}
				}
				if err == nil {
					unreadySince = time.Time{}
					status.State = "ready"
					status.RelayURL = endpoint
					if time.Since(started) > 30*time.Second {
						backoff = time.Second
					}
				} else {
					if unreadySince.IsZero() {
						unreadySince = time.Now()
					}
					if time.Since(started) < 30*time.Second {
						status.State = "starting"
					}
				}
				logMu.Lock()
				detail := diagnostic
				status.EdgeLocations = slices.Clone(locations)
				if err == nil {
					diagnostic = ""
				}
				logMu.Unlock()
				if err != nil && (detail != "" || time.Since(started) >= 30*time.Second) {
					cause := err
					if detail != "" {
						cause = errors.New(detail)
					}
					status.LastError = model.PublicError(model.WrapError(model.ErrorUnavailable, "NAS 尚未连通 Cloudflare", true, cause))
				}
				if err != nil && !unreadySince.IsZero() && time.Since(unreadySince) >= unreadyThreshold {
					unreadyFor := time.Since(unreadySince)
					s.logger.Warn("cloudflared unready watchdog triggered; restarting",
						"unready_for", unreadyFor.Round(time.Second).String(),
						"error", model.SafeText(err.Error()),
					)
					status.State = "reconnecting"
					s.publishCloudflare(status)
					terminate()
					retryAt = time.Now().Add(backoff)
					backoff = min(backoff*2, 30*time.Second)
				} else {
					s.publishCloudflare(status)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func readQuickTunnel(ctx context.Context, client *http.Client, address string) (string, error) {
	read := func(path string) (*http.Response, error) {
		r, err := http.NewRequestWithContext(ctx, "GET", "http://"+address+path, nil)
		if err != nil {
			return nil, err
		}
		return client.Do(r)
	}
	response, err := read("/ready")
	if err != nil {
		return "", err
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("cloudflared is not ready (HTTP %d)", response.StatusCode)
	}
	response, err = read("/quicktunnel")
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("read quick tunnel hostname: HTTP %d", response.StatusCode)
	}
	var result struct {
		Hostname string `json:"hostname"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&result); err != nil {
		return "", err
	}
	hostname := strings.TrimPrefix(result.Hostname, "https://")
	target, err := url.Parse("wss://" + hostname + "/relay/v1/wireguard")
	if err != nil || target.Host != hostname || !strings.HasSuffix(hostname, ".trycloudflare.com") || strings.ContainsAny(hostname, "/:@?#\\") {
		return "", errors.New("invalid quick tunnel hostname")
	}
	return target.String(), nil
}

// The CLI's --edge override changes only the NAS-to-CF connector destination.
func cloudflaredArguments(settings model.CloudflareSettings, metrics string, port uint16) []string {
	args := []string{"--config", "/dev/null", "tunnel", "--no-autoupdate", "--protocol", settings.Protocol, "--edge-ip-version", settings.IPVersion, "--metrics", metrics, "--output", "json", "--url", "http://127.0.0.1:" + strconv.Itoa(int(port))}
	if settings.EdgeIP != "" {
		args = append(args, "--edge", net.JoinHostPort(settings.EdgeIP, "7844"))
	}
	return args
}

// TCP policy changes reset affected business sessions, never re-provision a Quick Tunnel.
func sameCFConnector(a, b model.CloudflareSettings) bool {
	return a.Enabled == b.Enabled && a.Protocol == b.Protocol && a.IPVersion == b.IPVersion && a.EdgeIP == b.EdgeIP
}
