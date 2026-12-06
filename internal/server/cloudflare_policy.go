package server

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type policyNetwork interface {
	CloudflarePolicy(context.Context, model.CloudflarePolicy) (model.CloudflareTCPStatus, error)
}
type cfSessions struct {
	mu       sync.Mutex
	ports    map[uint16]bool
	pressure map[uint16]func() bool
	cancel   map[uint16]context.CancelFunc
}

func (s *Service) applyCloudflarePolicy(ctx context.Context, settings model.CloudflareSettings, reset bool) (model.CloudflareTCPStatus, error) {
	s.cfPolicyMu.Lock()
	defer s.cfPolicyMu.Unlock()
	settings = s.cfRuntimeSettings()
	if !settings.Enabled {
		settings.TCP.Algorithm = "system"
	}
	network, ok := s.network.(policyNetwork)
	if !ok {
		if settings.TCP.WithDefaults().Algorithm == "system" {
			return model.CloudflareTCPStatus{Algorithm: "system", State: "ready"}, nil
		}
		return model.CloudflareTCPStatus{}, errors.New("privileged Cloudflare TCP engine is unavailable")
	}
	s.cfSessions.mu.Lock()
	pressure := false
	ports := []uint16{}
	for p := range s.cfSessions.ports {
		ports = append(ports, p)
		if check := s.cfSessions.pressure[p]; check != nil && check() {
			pressure = true
		}
	}
	s.cfSessions.mu.Unlock()
	slices.Sort(ports)
	if !reset && ctx.Value(policyForceKey{}) != true && s.cfPolicyCache.settings == settings && s.cfPolicyCache.pressure == pressure && slices.Equal(s.cfPolicyCache.ports, ports) && time.Since(s.cfPolicyCache.at) < 200*time.Millisecond {
		return s.cfPolicyCache.status, nil
	}
	status, err := network.CloudflarePolicy(ctx, model.CloudflarePolicy{TCP: settings.TCP.WithDefaults(), RelayPorts: ports, Reset: reset, Pressure: pressure})
	if err == nil {
		s.cfPolicyCache = cfPolicyCache{settings: settings, ports: ports, pressure: pressure, at: time.Now(), status: status}
	}
	return status, err
}
func (s *Service) registerCloudflareRelay(parent context.Context, port uint16) (context.Context, func(), error) {
	ctx, cancel := context.WithCancel(parent)
	s.cfSessions.mu.Lock()
	if s.cfSessions.ports == nil {
		s.cfSessions.ports = map[uint16]bool{}
		s.cfSessions.cancel = map[uint16]context.CancelFunc{}
	}
	s.cfSessions.ports[port] = true
	s.cfSessions.cancel[port] = cancel
	s.cfSessions.mu.Unlock()
	done := make(chan struct{})
	cleanup := func() {
		cancel()
		<-done
		s.cfSessions.mu.Lock()
		delete(s.cfSessions.ports, port)
		delete(s.cfSessions.pressure, port)
		delete(s.cfSessions.cancel, port)
		s.cfSessions.mu.Unlock()
		restore, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, _ = s.applyCloudflarePolicy(restore, s.cfRuntimeSettings(), false)
	}
	settings := s.cfRuntimeSettings()
	_, err := s.applyCloudflarePolicy(ctx, settings, false)
	if err != nil {
		close(done)
		cleanup()
		return ctx, func() {}, err
	}
	go func() {
		defer close(done)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := s.applyCloudflarePolicy(ctx, s.cfRuntimeSettings(), false); err != nil {
					s.logger.Error("Cloudflare TCP policy failed", "error", err)
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cleanup, nil
}
func (s *Service) stopCloudflareSessions() {
	s.cfSessions.mu.Lock()
	defer s.cfSessions.mu.Unlock()
	for _, stop := range s.cfSessions.cancel {
		stop()
	}
}

// Serialize the apply/confirm/rollback transaction separately from snapshot
// publication; the connector must remain able to publish readiness while waiting.
func (s *Service) UpdateNetworks(ctx context.Context, update NetworkUpdate) (model.ServerState, error) {
	s.cfUpdate.Lock()
	defer s.cfUpdate.Unlock()
	if update.Cloudflare == nil {
		return s.updateNetworksLocked(ctx, update)
	}
	if s.cfOptimizing.Load() && ctx.Value(optimizationApplyKey{}) != true {
		return model.ServerState{}, model.NewError(model.ErrorConflict, "Cloudflare optimization in progress", true)
	}
	previousState := s.Snapshot()
	previous := previousState.Settings.Cloudflare.WithDefaults()
	next := update.Cloudflare.WithDefaults()
	if err := next.Validate(); err != nil {
		return model.ServerState{}, model.WrapError(model.ErrorInvalidArgument, "invalid Cloudflare settings", false, err)
	}
	if next == previous {
		return s.updateNetworksLocked(ctx, update)
	}
	// DNS membership is checked at the actual write boundary, not just in the UI.
	if next.EdgeIP != "" {
		ips, err := cf.ConnectorCandidates(ctx, s.cfResolver, next.IPVersion)
		if err != nil {
			return model.ServerState{}, err
		}
		if !slices.Contains(ips, next.EdgeIP) {
			return model.ServerState{}, model.NewError(model.ErrorInvalidArgument, "selected tunnel IP is not in current DNS candidates", false)
		}
	}

	s.cfOverride.Store(&next)
	oldInstance := s.snapshot().cloudflare.InstanceID
	if sameCFConnector(previous, next) {
		oldInstance = ""
	}
	s.stopCloudflareSessions()
	needsPolicy := next.TCP != previous.TCP
	if _, ok := s.network.(policyNetwork); ok {
		needsPolicy = true
	}
	if needsPolicy {
		status, err := s.applyCloudflarePolicy(ctx, next, true)
		if err == nil && next.Enabled && next.TCP != previous.TCP && next.TCP.Algorithm == "fncpn" && status.Algorithm == "system" && status.Error != "" {
			err = model.NewError(model.ErrorUnavailable, status.Error, false)
		}
		if err != nil {
			s.cfOverride.Store(&previous)
			restore, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			_, rollback := s.applyCloudflarePolicy(restore, previous, true)
			s.cfOverride.Store(nil)
			return model.ServerState{}, errors.Join(err, rollback)
		}
	}
	state, err := s.updateNetworksLocked(ctx, NetworkUpdate{Cloudflare: &next, OverlayCIDR: update.OverlayCIDR, ListenPort: update.ListenPort, LANCIDRs: update.LANCIDRs, DNSSuffix: update.DNSSuffix})
	if err == nil && next.Enabled && s.cloudflareRequested.Load() && s.cfRunning.Load() != nil {
		confirm, stop := context.WithTimeout(ctx, 35*time.Second)
		_, err = s.waitCloudflare(confirm, next, oldInstance)
		stop()
	}
	if err != nil {
		restore, stop := context.WithTimeout(context.Background(), 40*time.Second)
		defer stop()
		s.cfOverride.Store(&previous)
		_, rollback := s.updateNetworksLocked(context.WithValue(restore, optimizationApplyKey{}, true), NetworkUpdate{Cloudflare: &previous, OverlayCIDR: &previousState.Settings.OverlayCIDR, ListenPort: &previousState.Settings.ListenPort, LANCIDRs: &previousState.Settings.LANCIDRs, DNSSuffix: &previousState.Settings.DNSSuffix})
		if needsPolicy {
			_, policyErr := s.applyCloudflarePolicy(restore, previous, true)
			rollback = errors.Join(rollback, policyErr)
		}
		if previous.Enabled && s.cloudflareRequested.Load() && s.cfRunning.Load() != nil {
			_, readyErr := s.waitCloudflare(restore, previous, "")
			rollback = errors.Join(rollback, readyErr)
		}
		s.cfOverride.Store(nil)
		return model.ServerState{}, errors.Join(err, rollback)
	}
	s.cfOverride.Store(nil)
	return state, nil
}

type policyForceKey struct{}
type cfPolicyCache struct {
	pressure bool
	settings model.CloudflareSettings
	ports    []uint16
	at       time.Time
	status   model.CloudflareTCPStatus
}

func (s *Service) setCloudflareQueuePressure(port uint16, check func() bool) {
	s.cfSessions.mu.Lock()
	defer s.cfSessions.mu.Unlock()
	if s.cfSessions.pressure == nil {
		s.cfSessions.pressure = map[uint16]func() bool{}
	}
	s.cfSessions.pressure[port] = check
}
