package client

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/privileged"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

func TestPrivilegedLifecycleEventsIdentifyPowerResume(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := &Manager{
		privileged: &powerResumeLifecycleWatcher{
			fakePrivilegedNetwork: &fakePrivilegedNetwork{},
			result: privileged.WatchResult[privileged.ClientStatus]{
				Changed:    true,
				Generation: 1,
				Status:     privileged.ClientStatus{PowerResumeGeneration: 1},
			},
		},
		logger: slog.Default(),
	}
	events := manager.privilegedLifecycleEvents(ctx)
	select {
	case event := <-events:
		if !event.powerResumed {
			t.Fatal("power resume generation was not identified by the daemon lifecycle watcher")
		}
		work := privilegedLifecycleWork(event)
		if work&workPrivileged == 0 || work&workHealth == 0 {
			t.Fatalf("resume event work = %v, want privileged and health checks", work)
		}
	case <-time.After(time.Second):
		t.Fatal("privileged lifecycle watcher did not deliver the resume event")
	}
}

func TestPublishPrivilegedLifecycleEventPreservesResumeWhileCoalescing(t *testing.T) {
	events := make(chan privilegedLifecycleEvent, 1)
	events <- privilegedLifecycleEvent{}
	publishPrivilegedLifecycleEvent(events, privilegedLifecycleEvent{powerResumed: true})
	if event := <-events; !event.powerResumed {
		t.Fatal("coalescing dropped the pending power-resume signal")
	}
}

type powerResumeLifecycleWatcher struct {
	*fakePrivilegedNetwork
	result privileged.WatchResult[privileged.ClientStatus]
	called atomic.Bool
}

func (w *powerResumeLifecycleWatcher) WatchLifecycle(ctx context.Context, _ uint64) (privileged.WatchResult[privileged.ClientStatus], error) {
	if w.called.CompareAndSwap(false, true) {
		return w.result, nil
	}
	<-ctx.Done()
	return privileged.WatchResult[privileged.ClientStatus]{}, ctx.Err()
}

func newRecoveryTestManager(t *testing.T, store *ConfigStore, network *fakePrivilegedNetwork, remote RemoteFactory) *Manager {
	t.Helper()
	if remote == nil {
		remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
			return &fakeRemoteService{
				bootstrap:     Bootstrap{ServerVersion: version.Current, Administrator: true},
				configuration: managerClientConfiguration(),
			}, nil
		}
	}
	manager, err := NewManager(ManagerOptions{
		Store: store, Discoverer: fakeDiscoverer{}, Remote: remote,
		Privileged: network, Bridge: &fakeBridge{}, Probe: fakeLocalProbe{reachable: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

func TestManagerWatchDiscardsOldSessionCookiesAndConfiguration(t *testing.T) {
	for _, action := range []string{"logout", "forget", "authorize", "disconnect"} {
		t.Run(action, func(t *testing.T) {
			store := configuredManagerStore(t)
			started := make(chan context.Context, 1)
			release := make(chan struct{})
			var calls atomic.Int32
			remote := func(_ string, _ []Cookie, save func([]Cookie) error) (RemoteService, error) {
				return &fakeWatchingRemoteService{
					fakeRemoteService: &fakeRemoteService{
						bootstrap:     Bootstrap{ServerVersion: version.Current, Administrator: true},
						configuration: managerClientConfiguration(),
					},
					watch: func(ctx context.Context, _, _ string) (ConfigurationWatchResult, error) {
						if calls.Add(1) != 1 {
							<-ctx.Done()
							return ConfigurationWatchResult{}, ctx.Err()
						}
						started <- ctx
						// Model a response already delivered despite cancellation.
						<-release
						if err := save([]Cookie{{Name: "fnos-token", Value: "obsolete"}}); err != nil {
							return ConfigurationWatchResult{}, err
						}
						changed := managerClientConfiguration()
						changed.AllowedIPs = append(changed.AllowedIPs, "192.168.72.0/24")
						return ConfigurationWatchResult{Changed: true, Cursor: "obsolete", Configuration: changed}, nil
					},
				}, nil
			}
			manager := newRecoveryTestManager(t, store, &fakePrivilegedNetwork{}, remote)
			manager.setStatus(model.ClientLocal, "local", "", nil)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); manager.watchConfiguration(ctx) }()
			var requestContext context.Context
			select {
			case requestContext = <-started:
			case <-time.After(time.Second):
				cancel()
				t.Fatal("watch did not start")
			}
			var err error
			switch action {
			case "logout":
				err = manager.Logout(context.Background())
			case "forget":
				err = manager.Forget(context.Background())
			case "authorize":
				err = manager.Authorize(context.Background(), "home-nas", []Cookie{{Name: "fnos-token", Value: "new"}})
			case "disconnect":
				err = manager.Disconnect(context.Background())
			}
			canceled := requestContext.Err() != nil
			cancel()
			close(release)
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("watch did not stop")
			}
			if err != nil || !canceled {
				t.Fatalf("action err=%v request canceled=%v", err, canceled)
			}
			cookies, err := store.LoadCookies("home-nas")
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "logout", "forget":
				if len(cookies) != 0 {
					t.Fatal("old response restored deleted credentials")
				}
			case "authorize":
				if len(cookies) != 1 || cookies[0].Value != "new" {
					t.Fatal("old response overwrote new authorization")
				}
			case "disconnect":
				if len(cookies) != 1 || cookies[0].Value != "token" {
					t.Fatal("old response committed after disconnect")
				}
			}
			config, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			if config != nil && len(config.Configuration.AllowedIPs) != 2 {
				t.Fatal("old response overwrote configuration")
			}
		})
	}
}

func TestManagerBackgroundRecoveryHonorsConnectionIntent(t *testing.T) {
	store := configuredManagerStore(t)
	network := &fakePrivilegedNetwork{}
	manager := newRecoveryTestManager(t, store, network, nil)
	manager.setStatus(model.ClientAuthRequired, "", "", nil)
	changed := managerClientConfiguration()
	changed.AllowedIPs = append(changed.AllowedIPs, "192.168.72.0/24")
	if err := manager.applyWatchedConfiguration(context.Background(), changed); err != nil {
		t.Fatal(err)
	}
	if err := manager.runConnectionWork(context.Background(), workReconcile, nil); err != nil {
		t.Fatal(err)
	}
	manager.maintainPrivileged(context.Background())
	manager.maintainHealth(context.Background())
	if manager.Status().State != model.ClientAuthRequired || network.removed != 0 {
		t.Fatal("background activity resumed an authorization-blocked client")
	}
	if err := manager.Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.runConnectionWork(context.Background(), workReconcile, nil); err != nil {
		t.Fatal(err)
	}
	config, _ := store.Load()
	if config.AutoConnect || manager.Status().State != model.ClientPaused {
		t.Fatal("network event enabled automatic connection")
	}
}

func TestManagerResumesWhenConsolePermissionReturns(t *testing.T) {
	network := &fakePrivilegedNetwork{err: model.NewError(model.ErrorPermissionDenied, "not console owner", false)}
	store := configuredManagerStore(t)
	manager := newRecoveryTestManager(t, store, network, nil)
	manager.setStatus(model.ClientDirect, "ipv6", "utun9", nil)
	manager.maintainPrivileged(context.Background())
	manager.maintainHealth(context.Background())
	if manager.Status().State != model.ClientPaused {
		t.Fatalf("permission blocked state=%s", manager.Status().State)
	}
	network.err = nil
	manager.maintainPrivileged(context.Background())
	if manager.Status().State != model.ClientLocal {
		t.Fatalf("permission recovery state=%s", manager.Status().State)
	}
	config, _ := store.Load()
	if !config.AutoConnect {
		t.Fatal("temporary permission failure changed user intent")
	}
}

func TestDegradedRootIsUnhealthyEvenWithRecentHandshake(t *testing.T) {
	now := time.Now()
	err := clientNetworkHealthError(model.ClientDirect, model.ClientPrivilegedStatus{
		Active: true, Degraded: true, LastHandshake: &now,
	}, nil, false)
	if err == nil {
		t.Fatal("degraded root was considered healthy")
	}
}

func TestWatchRetriesWhenRelayRenewedCredentialsInFlight(t *testing.T) {
	store := configuredManagerStore(t)
	var calls atomic.Int32
	recovered := make(chan struct{}, 1)
	remote := func(_ string, cookies []Cookie, _ func([]Cookie) error) (RemoteService, error) {
		return &fakeWatchingRemoteService{
			fakeRemoteService: &fakeRemoteService{configuration: managerClientConfiguration()},
			watch: func(ctx context.Context, _, _ string) (ConfigurationWatchResult, error) {
				if calls.Add(1) == 1 {
					updated := append([]Cookie(nil), cookies...)
					updated[0].Value = "renewed-by-relay"
					if err := store.MergeCookies("home-nas", cookies, updated); err != nil {
						return ConfigurationWatchResult{}, err
					}
					return ConfigurationWatchResult{}, model.NewError(model.ErrorAuthRequired, "old session rejected", false)
				}
				if len(cookies) == 1 && cookies[0].Value == "renewed-by-relay" {
					recovered <- struct{}{}
				}
				<-ctx.Done()
				return ConfigurationWatchResult{}, ctx.Err()
			},
		}, nil
	}
	manager := newRecoveryTestManager(t, store, &fakePrivilegedNetwork{}, remote)
	manager.setStatus(model.ClientLocal, "local", "", nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); manager.watchConfiguration(ctx) }()
	select {
	case <-recovered:
	case <-time.After(3 * time.Second):
		cancel()
		<-done
		t.Fatal("watch did not retry with concurrently renewed credentials")
	}
	cancel()
	<-done
	if manager.Status().State == model.ClientAuthRequired {
		t.Fatal("stale authentication rejection disconnected the client")
	}
}

func TestWatchRecoversNativeSessionBeforeRequiringLogin(t *testing.T) {
	store := configuredManagerStore(t)
	secret := "c2VjcmV0"
	if err := store.SaveNativeSession(NativeSession{
		Version: nativeSessionVersion, FNID: "home-nas", Username: "admin",
		DeviceID: "stable-device", Token: "expired", LongToken: "long",
		Secret: secret, UpdatedAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	authenticator := &fakeNativeAuthenticator{recovered: NativeSession{
		Version: nativeSessionVersion, FNID: "home-nas", Username: "admin",
		DeviceID: "stable-device", Token: "recovered", LongToken: "long",
		Secret: secret, UpdatedAt: time.Now(),
	}}
	var calls atomic.Int32
	retried := make(chan struct{}, 1)
	remote := func(_ string, cookies []Cookie, _ func([]Cookie) error) (RemoteService, error) {
		return &fakeWatchingRemoteService{
			fakeRemoteService: &fakeRemoteService{configuration: managerClientConfiguration()},
			watch: func(ctx context.Context, _, _ string) (ConfigurationWatchResult, error) {
				if calls.Add(1) == 1 {
					return ConfigurationWatchResult{}, model.NewError(
						model.ErrorAuthRequired, "expired gateway session", false,
					)
				}
				for _, cookie := range cookies {
					if cookie.Name == "fnos-token" && cookie.Value == "recovered" {
						retried <- struct{}{}
						break
					}
				}
				<-ctx.Done()
				return ConfigurationWatchResult{}, ctx.Err()
			},
		}, nil
	}
	manager, err := NewManager(ManagerOptions{
		Store: store, Discoverer: fakeDiscoverer{}, Remote: remote,
		Privileged: &fakePrivilegedNetwork{}, Bridge: &fakeBridge{},
		Probe: fakeLocalProbe{reachable: true}, Authenticator: authenticator,
	})
	if err != nil {
		t.Fatal(err)
	}
	manager.setStatus(model.ClientLocal, "local", "", nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); manager.watchConfiguration(ctx) }()
	select {
	case <-retried:
	case <-time.After(3 * time.Second):
		cancel()
		<-done
		t.Fatal("configuration watch did not retry with recovered native session")
	}
	cancel()
	<-done
	if authenticator.recoverCalls.Load() != 1 ||
		manager.Status().State == model.ClientAuthRequired {
		t.Fatal("native recovery did not preserve the connected state")
	}
}

func TestRelayAuthenticationFailureRecoversNativeSession(t *testing.T) {
	store := configuredManagerStore(t)
	secret := "c2VjcmV0"
	if err := store.SaveNativeSession(NativeSession{
		Version: nativeSessionVersion, FNID: "home-nas", Username: "admin",
		DeviceID: "stable-device", Token: "expired", LongToken: "long",
		Secret: secret, UpdatedAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	authenticator := &fakeNativeAuthenticator{recovered: NativeSession{
		Version: nativeSessionVersion, FNID: "home-nas", Username: "admin",
		DeviceID: "stable-device", Token: "recovered", LongToken: "long",
		Secret: secret, UpdatedAt: time.Now(),
	}}
	bridge := &fakeBridge{connected: true, events: make(chan error, 1)}
	manager, err := NewManager(ManagerOptions{
		Store: store, Discoverer: fakeDiscoverer{},
		Remote: func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
			return &fakeRemoteService{configuration: managerClientConfiguration()}, nil
		},
		Privileged: &fakePrivilegedNetwork{}, Bridge: bridge,
		Probe: fakeLocalProbe{reachable: true}, Authenticator: authenticator,
	})
	if err != nil {
		t.Fatal(err)
	}
	manager.setStatus(model.ClientRelay, "fn-connect", "utun9", nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); manager.Run(ctx) }()
	bridge.events <- model.NewError(model.ErrorAuthRequired, "relay token expired", false)
	deadline := time.Now().Add(3 * time.Second)
	for manager.Status().State != model.ClientLocal && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if authenticator.recoverCalls.Load() != 1 ||
		manager.Status().State != model.ClientLocal {
		t.Fatalf("relay recovery state=%s calls=%d",
			manager.Status().State, authenticator.recoverCalls.Load())
	}
}

func TestPowerResumeReconnectsImmediatelyDespiteCooldownAndDeadRelay(t *testing.T) {
	store := configuredManagerStore(t)
	now := time.Now()
	watcher := &powerResumeLifecycleWatcher{
		fakePrivilegedNetwork: &fakePrivilegedNetwork{
			status: model.ClientPrivilegedStatus{Active: true, Interface: "FnCPN", LastHandshake: &now},
		},
		result: privileged.WatchResult[privileged.ClientStatus]{
			Changed:    true,
			Generation: 1,
			Status:     privileged.ClientStatus{PowerResumeGeneration: 1},
		},
	}
	bridge := &fakeBridge{connected: false, events: make(chan error, 1)}
	manager, err := NewManager(ManagerOptions{
		Store:      store,
		Discoverer: fakeDiscoverer{},
		Remote: func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
			return &fakeRemoteService{
				bootstrap:     Bootstrap{ServerVersion: version.Current, Administrator: true},
				configuration: managerClientConfiguration(),
			}, nil
		},
		Privileged: watcher,
		Bridge:     bridge,
		Probe:      fakeLocalProbe{reachable: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate pre-sleep state: ClientRelay with active Wintun, dead relay bridge,
	// armed 60s reconnect backoff, and cached network fingerprint.
	manager.setStatus(model.ClientRelay, "fn-connect", "FnCPN", nil)
	manager.mu.Lock()
	manager.reconnectBackoff = maxReconnectBackoff
	manager.reconnectRetryAfter = time.Now().Add(maxReconnectBackoff)
	manager.directRetryAfter = time.Now().Add(5 * time.Minute)
	manager.lastNetworkFingerprint = "unchanged-wifi"
	manager.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); manager.Run(ctx) }()

	deadline := time.Now().Add(3 * time.Second)
	for manager.Status().State != model.ClientLocal && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	if manager.Status().State != model.ClientLocal {
		t.Fatalf("power resume did not reconnect immediately despite cooldown and dead relay: state=%s err=%+v",
			manager.Status().State, manager.Status().LastError)
	}
	if manager.lastNetworkFingerprint == "unchanged-wifi" {
		t.Fatal("power resume did not clear stale network fingerprint")
	}
}

func TestPowerResumeRespectsUserDisconnectedIntent(t *testing.T) {
	store := configuredManagerStore(t)
	cfg, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoConnect = false
	if err := store.Save(*cfg); err != nil {
		t.Fatal(err)
	}
	network := &fakePrivilegedNetwork{}
	manager := newRecoveryTestManager(t, store, network, nil)
	manager.setStatus(model.ClientPaused, "", "", nil)
	if err := manager.runConnectionWork(context.Background(), workPowerResume|workPrivileged|workHealth, nil); err != nil {
		t.Fatal(err)
	}
	if manager.Status().State != model.ClientPaused {
		t.Fatalf("power resume reconnected a user-paused client: state=%s", manager.Status().State)
	}
}

func TestApplyPlanNormalizesTransientErrorAsRetryable(t *testing.T) {
	store := configuredManagerStore(t)
	network := &fakePrivilegedNetwork{err: errors.New("create Wintun adapter: device not ready")}
	manager := newRecoveryTestManager(t, store, network, nil)
	_, err := manager.applyPlan(context.Background(), model.ClientPlan{Mode: "relay"})
	if err == nil {
		t.Fatal("expected applyPlan error")
	}
	typed := model.AsError(err)
	if !typed.Retryable || typed.Code != model.ErrorUnavailable {
		t.Fatalf("untyped applyPlan error must normalize to retryable unavailable, got code=%s retryable=%v", typed.Code, typed.Retryable)
	}
	_ = manager.fail(err)
	cfg, _ := store.Load()
	if manager.Status().State != model.ClientReconnecting || !canAutoConnect(cfg, manager.Status()) {
		t.Fatalf("transient apply failure must stay auto-reconnectable, got state=%s canAutoConnect=%v",
			manager.Status().State, canAutoConnect(cfg, manager.Status()))
	}

	// Typed non-retryable permission errors must remain preserved.
	network.err = model.NewError(model.ErrorPermissionDenied, "not console owner", false)
	_, permErr := manager.applyPlan(context.Background(), model.ClientPlan{Mode: "relay"})
	permTyped := model.AsError(permErr)
	if permTyped.Code != model.ErrorPermissionDenied || permTyped.Retryable {
		t.Fatalf("typed permission error was altered: code=%s retryable=%v", permTyped.Code, permTyped.Retryable)
	}
}

func TestRelayUDPReadErrorReconnectsInsteadOfTerminalError(t *testing.T) {
	store := configuredManagerStore(t)
	bridge := &fakeBridge{connected: true, events: make(chan error, 1)}
	network := &fakePrivilegedNetwork{}
	manager, err := NewManager(ManagerOptions{
		Store: store, Discoverer: fakeDiscoverer{},
		Remote: func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
			return &fakeRemoteService{
				bootstrap:     Bootstrap{ServerVersion: version.Current, Administrator: true},
				configuration: managerClientConfiguration(),
			}, nil
		},
		Privileged: network, Bridge: bridge, Probe: fakeLocalProbe{reachable: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	manager.setStatus(model.ClientRelay, "fn-connect", "FnCPN", nil)
	udpErr := model.WithOperation(model.WrapError(model.ErrorUnavailable, "local WireGuard receive failed", true, errors.New("wsarecvfrom: connection reset")), "relay.udp_read")
	manager.handleRelayFailure(context.Background(), udpErr)
	if manager.Status().State != model.ClientLocal {
		t.Fatalf("relay.udp_read did not recover automatically: state=%s err=%+v",
			manager.Status().State, manager.Status().LastError)
	}
}
