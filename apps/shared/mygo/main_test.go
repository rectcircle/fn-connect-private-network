package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type recordedCall struct {
	method string
	params any
}

type fakeDaemon struct {
	mu           sync.Mutex
	status       model.ClientStatus
	diagnostics  model.ClientDiagnostics
	generation   uint64
	calls        []recordedCall
	watchCh      chan client.StatusWatchResult
	unavailable  bool
	accessCode   bool
	adminURL     string
	adminErr     error
	authHandler  func(client.NativeAuthorization) error
	nextReqSeq   int
}

func newFakeDaemon(initial model.ClientStatus) *fakeDaemon {
	return &fakeDaemon{
		status:  initial,
		watchCh: make(chan client.StatusWatchResult, 16),
	}
}

func (f *fakeDaemon) pushStatus(st model.ClientStatus) {
	f.mu.Lock()
	f.status = st
	f.diagnostics.Status = st
	f.generation++
	gen := f.generation
	f.mu.Unlock()
	f.watchCh <- client.StatusWatchResult{
		Changed:    true,
		Generation: gen,
		Status:     st,
	}
}

func (f *fakeDaemon) callCount(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c.method == method {
			n++
		}
	}
	return n
}

func (f *fakeDaemon) recordedCalls() []recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func (f *fakeDaemon) Call(ctx context.Context, method string, params, result any) error {
	f.mu.Lock()
	f.calls = append(f.calls, recordedCall{method: method, params: params})
	unavail := f.unavailable
	f.mu.Unlock()

	if unavail {
		err := model.NewError(model.ErrorUnavailable, "daemon is unavailable", true)
		err.Operation = "ipc." + method
		return err
	}

	switch method {
	case client.MethodStatus:
		f.mu.Lock()
		st := f.status
		f.mu.Unlock()
		return assignJSON(result, st)
	case client.MethodDiagnose:
		f.mu.Lock()
		diag := f.diagnostics
		diag.Status = f.status
		f.mu.Unlock()
		return assignJSON(result, diag)
	case client.MethodWatchStatus:
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev := <-f.watchCh:
			return assignJSON(result, ev)
		}
	case client.MethodConnect:
		f.mu.Lock()
		f.status = model.ClientStatus{State: model.ClientDirect, Path: "ipv6", Interface: "utun7", MTU: 1380}
		st := f.status
		f.mu.Unlock()
		return assignJSON(result, st)
	case client.MethodDisconnect:
		f.mu.Lock()
		f.status = model.ClientStatus{State: model.ClientPaused}
		st := f.status
		f.mu.Unlock()
		return assignJSON(result, st)
	case client.MethodRetry:
		f.mu.Lock()
		f.status = model.ClientStatus{State: model.ClientProbing}
		st := f.status
		f.mu.Unlock()
		return assignJSON(result, st)
	case client.MethodContinueRemote:
		f.mu.Lock()
		f.status = model.ClientStatus{State: model.ClientRelay, Path: "fn-connect"}
		st := f.status
		f.mu.Unlock()
		return assignJSON(result, st)
	case client.MethodDetectAccessCode:
		f.mu.Lock()
		req := f.accessCode
		f.mu.Unlock()
		return assignJSON(result, client.AccessCodeStatus{Required: req})
	case client.MethodAuthorizationBegin:
		f.mu.Lock()
		f.nextReqSeq++
		reqID := "req-" + string(rune('0'+f.nextReqSeq))
		f.mu.Unlock()
		return assignJSON(result, client.AuthorizationResult{RequestID: reqID, State: "pending"})
	case client.MethodAuthorizeNative:
		var input client.NativeAuthorization
		if err := assignJSON(&input, params); err != nil {
			return err
		}
		f.mu.Lock()
		handler := f.authHandler
		f.mu.Unlock()
		if handler != nil {
			if err := handler(input); err != nil {
				return err
			}
		}
		f.mu.Lock()
		f.status = model.ClientStatus{State: model.ClientLocal, Path: "local"}
		f.diagnostics.FNID = input.FNID
		f.diagnostics.Username = input.Username
		f.mu.Unlock()
		return nil
	case client.MethodAuthorizationCancel:
		return nil
	case client.MethodAdminProxy:
		f.mu.Lock()
		u := f.adminURL
		e := f.adminErr
		f.mu.Unlock()
		if e != nil {
			return e
		}
		return assignJSON(result, map[string]string{"url": u})
	default:
		return model.NewError(model.ErrorInvalidArgument, "unsupported method: "+method, false)
	}
}

func assignJSON(dst, src any) error {
	if dst == nil {
		return nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func waitUntil(t *testing.T, tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; current texts: %q", desc, tt.Texts())
}

func assertCleanTester(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside any binding: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects found: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("signals written inside owned scope: %v", ow)
	}
}

func TestRepoReuse(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")

	catalog, err := loadLocalizationCatalog(repoRoot)
	if err != nil {
		t.Fatalf("load localization/messages.json: %v", err)
	}
	if got := catalog["尚未连接"]; got != "Not connected" {
		t.Fatalf("unexpected translation for 尚未连接: %q", got)
	}

	iconInfo, err := os.Stat(brandingIconPath(repoRoot))
	if err != nil {
		t.Fatalf("stat assets/branding/AppIcon.png: %v", err)
	}
	if iconInfo.Size() == 0 {
		t.Fatalf("assets/branding/AppIcon.png is empty")
	}
}

func TestStatusSubscriptionAndActions(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")
	catalog, err := loadLocalizationCatalog(repoRoot)
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}

	daemon := newFakeDaemon(model.ClientStatus{State: model.ClientPaused})
	daemon.diagnostics = model.ClientDiagnostics{
		FNID:          "home-nas",
		Username:      "alice",
		ClientAddress: "100.64.0.2",
		NASAddress:    "100.64.0.1",
	}

	a := newApp(catalog, daemon)
	a.setLocale("en")
	a.watchRetryDelay = 10 * time.Millisecond
	tt := ui.NewTester(a.view, 520, 480)
	defer a.stop()

	waitUntil(t, tt, "initial paused status", func() bool {
		return tt.HasText("Disconnected") && tt.HasText("alice @ home-nas")
	})

	// Click Connect -> transitions to DIRECT (IPv6)
	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("click Connect: %v", err)
	}
	waitUntil(t, tt, "connected direct status", func() bool {
		return tt.HasText("Disconnect") && a.status.Peek().State == model.ClientDirect
	})
	if daemon.callCount(client.MethodConnect) != 1 {
		t.Fatalf("expected 1 connect call, got %d", daemon.callCount(client.MethodConnect))
	}

	// Push watch-client-status update -> Cloudflare relay
	daemon.pushStatus(model.ClientStatus{
		State:     model.ClientRelay,
		Path:      "cloudflare",
		Interface: "utun9",
		MTU:       1280,
		DNS:       model.DNSStatus{State: "ready", Suffix: "nas.internal"},
	})
	waitUntil(t, tt, "cloudflare watch update", func() bool {
		return a.status.Peek().Path == "cloudflare" && tt.HasText("utun9 · MTU 1280")
	})

	// Click Check again (retry)
	if err := tt.Click("Check again"); err != nil {
		t.Fatalf("click Check again: %v", err)
	}
	waitUntil(t, tt, "retry probing status", func() bool {
		return daemon.callCount(client.MethodRetry) == 1 && a.status.Peek().State == model.ClientProbing
	})

	// Push LocalNetworkWaiting -> Continue remote button
	daemon.pushStatus(model.ClientStatus{
		State:               model.ClientProbing,
		LocalNetworkWaiting: true,
	})
	waitUntil(t, tt, "continue remote label", func() bool {
		return a.status.Peek().LocalNetworkWaiting && tt.HasText(a.tr("继续远程连接"))
	})
	if err := tt.Click(a.tr("继续远程连接")); err != nil {
		t.Fatalf("click continue-remote: %v", err)
	}
	waitUntil(t, tt, "relay status after continue-remote", func() bool {
		return daemon.callCount(client.MethodContinueRemote) == 1 && a.status.Peek().State == model.ClientRelay
	})

	// Click Disconnect -> back to PAUSED
	if err := tt.Click("Disconnect"); err != nil {
		t.Fatalf("click Disconnect: %v", err)
	}
	waitUntil(t, tt, "paused status after disconnect", func() bool {
		return daemon.callCount(client.MethodDisconnect) == 1 && tt.HasText("Connect")
	})

	assertCleanTester(t, tt)
}

func TestDaemonUnavailableAndRecovery(t *testing.T) {
	daemon := newFakeDaemon(model.ClientStatus{State: model.ClientPaused})
	daemon.unavailable = true

	a := newApp(nil, daemon)
	a.watchRetryDelay = 15 * time.Millisecond
	tt := ui.NewTester(a.view, 520, 480)
	defer a.stop()

	waitUntil(t, tt, "daemon unavailable banner", func() bool {
		return !a.daemonReachable.Peek() && tt.HasText("客户端服务不可用")
	})

	// Bring daemon back online and push status through watch loop
	daemon.mu.Lock()
	daemon.unavailable = false
	daemon.mu.Unlock()
	daemon.pushStatus(model.ClientStatus{State: model.ClientLocal, Path: "local"})

	waitUntil(t, tt, "daemon recovery", func() bool {
		return a.daemonReachable.Peek() && tt.HasText("已连接 · 局域网")
	})

	assertCleanTester(t, tt)
}

func TestNativeLoginWithAccessCodeAnd2FA(t *testing.T) {
	daemon := newFakeDaemon(model.ClientStatus{State: model.ClientUnconfigured})
	daemon.accessCode = true

	var attempts []client.NativeAuthorization
	daemon.authHandler = func(in client.NativeAuthorization) error {
		attempts = append(attempts, in)
		if in.AccessCode == "" {
			err := model.NewError(model.ErrorFailedPrecondition, "access code required", false)
			err.RemoteCode = "ACCESS_CODE_REQUIRED"
			return err
		}
		if in.TwofaCode == "" {
			err := model.NewError(model.ErrorFailedPrecondition, "two-factor required", false)
			err.RemoteCode = "TWO_FACTOR_REQUIRED"
			return err
		}
		if in.TwofaCode != "123456" {
			err := model.NewError(model.ErrorFailedPrecondition, "invalid otp", false)
			err.RemoteCode = "TWO_FACTOR_CODE_INVALID"
			return err
		}
		return nil
	}

	a := newApp(nil, daemon)
	a.watchRetryDelay = 15 * time.Millisecond
	tt := ui.NewTester(a.view, 520, 620)
	defer a.stop()

	// UNCONFIGURED automatically opens native login form
	waitUntil(t, tt, "auto open login view", func() bool {
		return a.showLogin.Peek() && tt.HasText("登录并连接")
	})

	// Fill FNID and run detect-access-code
	a.fnID.Set("home-nas")
	tt.Frame()
	if err := tt.Click("自动检测"); err != nil {
		t.Fatalf("click detect access code: %v", err)
	}
	waitUntil(t, tt, "access code detected", func() bool {
		return a.needAccessCode.Peek() && tt.HasText("该 NAS 开启了访问码，请输入访问码")
	})

	// Submit username + password without access code -> ACCESS_CODE_REQUIRED keeps pending requestId
	a.username.Set("alice")
	a.password.Set("secret-pass")
	tt.Frame()
	if err := tt.Click("登录并连接"); err != nil {
		t.Fatalf("click submit 1: %v", err)
	}
	waitUntil(t, tt, "first attempt challenge", func() bool {
		return !a.busy.Peek() && len(attempts) == 1 && a.needAccessCode.Peek()
	})
	if a.password.Peek() != "" {
		t.Fatalf("password should be cleared after submit")
	}

	// Submit with access code -> TWO_FACTOR_REQUIRED reveals OTP field & reuses same requestId
	a.accessCode.Set("gate-pass")
	tt.Frame()
	if err := tt.Click("登录并连接"); err != nil {
		t.Fatalf("click submit 2: %v", err)
	}
	waitUntil(t, tt, "second attempt 2fa challenge", func() bool {
		return !a.busy.Peek() && len(attempts) == 2 && a.needTwofa.Peek() && tt.HasText("该账号需要两步验证，请输入 OTP")
	})
	if attempts[1].RequestID != attempts[0].RequestID {
		t.Fatalf("expected reused requestId %q, got %q", attempts[0].RequestID, attempts[1].RequestID)
	}
	if attempts[1].Password != "secret-pass" {
		t.Fatalf("expected cached password to be reused on second factor")
	}

	// Submit with OTP + trustDevice -> succeeds and returns to main status view
	a.twofaCode.Set("123456")
	a.trustDevice.Set(true)
	tt.Frame()
	if err := tt.Click("登录并连接"); err != nil {
		t.Fatalf("click submit 3: %v", err)
	}
	waitUntil(t, tt, "login success returns to main panel", func() bool {
		return !a.busy.Peek() && !a.showLogin.Peek() && tt.HasText("已连接 · 局域网")
	})
	if attempts[2].RequestID != attempts[0].RequestID {
		t.Fatalf("expected reused requestId %q on 2FA submit, got %q", attempts[0].RequestID, attempts[2].RequestID)
	}
	if !attempts[2].TrustDevice {
		t.Fatalf("expected trustDevice=true on 2FA submit")
	}
	if daemon.callCount(client.MethodAuthorizationBegin) != 1 {
		t.Fatalf("expected exactly 1 authorization-begin call, got %d", daemon.callCount(client.MethodAuthorizationBegin))
	}

	// Open login manually and cancel -> calls authorization-cancel if pending and returns to main
	if err := tt.Click("重新登录"); err != nil {
		t.Fatalf("click reopen login: %v", err)
	}
	waitUntil(t, tt, "manual login opened", func() bool {
		return a.showLogin.Peek()
	})
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click cancel: %v", err)
	}
	waitUntil(t, tt, "manual login closed", func() bool {
		return !a.showLogin.Peek()
	})

	assertCleanTester(t, tt)
}

type stubRuntime struct {
	mu     sync.Mutex
	status model.ClientStatus
}

func (s *stubRuntime) Status() model.ClientStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}
func (s *stubRuntime) Diagnose(context.Context) model.ClientDiagnostics {
	return model.ClientDiagnostics{Status: s.Status(), FNID: "ipc-nas", Username: "tester"}
}
func (s *stubRuntime) AdminProxyURL(context.Context) (string, error) { return "", errors.New("unused") }
func (s *stubRuntime) Authorize(context.Context, string, []client.Cookie) error { return nil }
func (s *stubRuntime) AuthorizeNative(context.Context, client.NativeCredentials) error { return nil }
func (s *stubRuntime) Connect(context.Context) error {
	s.mu.Lock()
	s.status = model.ClientStatus{State: model.ClientDirect, Path: "ipv6"}
	s.mu.Unlock()
	return nil
}
func (s *stubRuntime) Disconnect(context.Context) error {
	s.mu.Lock()
	s.status = model.ClientStatus{State: model.ClientPaused}
	s.mu.Unlock()
	return nil
}
func (s *stubRuntime) Retry(context.Context) error  { return nil }
func (s *stubRuntime) Logout(context.Context) error { return nil }
func (s *stubRuntime) Forget(context.Context) error { return nil }

func TestRealUnixSocketIPCRoundtrip(t *testing.T) {
	socketPath := fmt.Sprintf("/tmp/fncpn-mygo-ipc-%d.sock", os.Getpid())
	_ = os.Remove(socketPath)
	t.Cleanup(func() { _ = os.Remove(socketPath) })
	rt := &stubRuntime{status: model.ClientStatus{State: model.ClientPaused}}
	svc := client.NewWithRuntime(rt)

	srv := &ipc.Server{
		SocketPath: socketPath,
		Mode:       0o600,
		Handler:    svc,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ctx)
	}()

	// Wait for socket file to appear
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(socketPath); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	c := newIPCDaemonClient(socketPath)
	var st model.ClientStatus
	if err := c.Call(ctx, client.MethodStatus, nil, &st); err != nil {
		t.Fatalf("MethodStatus over unix socket: %v", err)
	}
	if st.State != model.ClientPaused {
		t.Fatalf("expected PAUSED, got %q", st.State)
	}

	if err := c.Call(ctx, client.MethodConnect, nil, &st); err != nil {
		t.Fatalf("MethodConnect over unix socket: %v", err)
	}
	if st.State != model.ClientDirect {
		t.Fatalf("expected DIRECT after connect, got %q", st.State)
	}

	var diag model.ClientDiagnostics
	if err := c.Call(ctx, client.MethodDiagnose, nil, &diag); err != nil {
		t.Fatalf("MethodDiagnose over unix socket: %v", err)
	}
	if diag.FNID != "ipc-nas" || diag.Username != "tester" {
		t.Fatalf("unexpected diagnostics: %+v", diag)
	}

	cancel()
	select {
	case <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("ipc server did not stop on cancel")
	}
}

func TestLiveDaemonStatusReadOnly(t *testing.T) {
	if os.Getenv("FNCPN_LIVE_PROBE") != "1" {
		t.Skip("set FNCPN_LIVE_PROBE=1 to probe local running daemon (read-only)")
	}
	c := newIPCDaemonClient("")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var st model.ClientStatus
	if err := c.Call(ctx, client.MethodStatus, nil, &st); err != nil {
		t.Fatalf("live MethodStatus (%s): %v", c.socketPath, err)
	}
	t.Logf("live daemon status: state=%s path=%s iface=%s mtu=%d dns=%s",
		st.State, st.Path, st.Interface, st.MTU, st.DNS.State)

	var watch client.StatusWatchResult
	if err := c.Call(ctx, client.MethodWatchStatus, client.StatusWatchRequest{After: 0}, &watch); err != nil {
		t.Fatalf("live MethodWatchStatus(after=0): %v", err)
	}
	t.Logf("live daemon watch: generation=%d changed=%v state=%s",
		watch.Generation, watch.Changed, watch.Status.State)

	var admin struct {
		URL string `json:"url"`
	}
	if err := c.Call(ctx, client.MethodAdminProxy, nil, &admin); err != nil {
		t.Logf("live MethodAdminProxy returned error (expected if non-admin or web session expired): %v", err)
	} else {
		parsed, err := validateAdminURL(admin.URL)
		if err != nil {
			t.Fatalf("live MethodAdminProxy returned invalid URL %q: %v", admin.URL, err)
		}
		t.Logf("live daemon admin-proxy validated: scheme=%s host=%s path=%s hasToken=%v",
			parsed.Scheme, parsed.Host, parsed.Path, parsed.Query().Get("fncpn_proxy") != "")
	}
}


type fakeTray struct {
	mu        sync.Mutex
	history   []trayState
	destroyed bool
}

func (f *fakeTray) Apply(st trayState) {
	f.mu.Lock()
	f.history = append(f.history, st)
	f.mu.Unlock()
}

func (f *fakeTray) Destroy() {
	f.mu.Lock()
	f.destroyed = true
	f.mu.Unlock()
}

func (f *fakeTray) latest() (trayState, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.history) == 0 {
		return trayState{}, false
	}
	return f.history[len(f.history)-1], true
}

func (f *fakeTray) isDestroyed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.destroyed
}

type fakeWindowHost struct {
	mu          sync.Mutex
	shows       int
	hides       int
	quits       int
	policies    []mygo.ActivationPolicy
}

func (h *fakeWindowHost) ShowWindow() {
	h.mu.Lock()
	h.shows++
	h.mu.Unlock()
}

func (h *fakeWindowHost) HideWindow() {
	h.mu.Lock()
	h.hides++
	h.mu.Unlock()
}

func (h *fakeWindowHost) SetActivationPolicy(p mygo.ActivationPolicy) {
	h.mu.Lock()
	h.policies = append(h.policies, p)
	h.mu.Unlock()
}

func (h *fakeWindowHost) RequestQuit() {
	h.mu.Lock()
	h.quits++
	h.mu.Unlock()
}

func (h *fakeWindowHost) lastPolicy() mygo.ActivationPolicy {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.policies) == 0 {
		return ""
	}
	return h.policies[len(h.policies)-1]
}

type fakeDaemonLifecycle struct {
	mu          sync.Mutex
	startedByUs bool
	ensureCalls int
	stopCalls   int
}

func (l *fakeDaemonLifecycle) EnsureStarted(context.Context) (bool, error) {
	l.mu.Lock()
	l.ensureCalls++
	started := l.startedByUs
	l.mu.Unlock()
	return started, nil
}

func (l *fakeDaemonLifecycle) StopIfStarted(context.Context, daemonClient) error {
	l.mu.Lock()
	l.stopCalls++
	l.mu.Unlock()
	return nil
}

func TestTrayStatusIconsAndTransitions(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")
	icons := loadTrayIcons(repoRoot)
	for _, variant := range []string{trayVariantConnected, trayVariantWorking, trayVariantAttention, trayVariantOffline} {
		if len(icons[variant]) == 0 {
			t.Fatalf("expected non-empty tray icon for variant %q", variant)
		}
	}

	daemon := newFakeDaemon(model.ClientStatus{State: model.ClientPaused})
	tray := &fakeTray{}
	host := &fakeWindowHost{}

	a := newApp(nil, daemon)
	a.watchRetryDelay = 15 * time.Millisecond
	a.setTray(tray)
	a.setWindowHost(host)

	tt := ui.NewTester(a.view, 520, 500)
	defer a.stop()

	waitUntil(t, tt, "initial offline tray state", func() bool {
		st, ok := tray.latest()
		return ok && st.Variant == trayVariantOffline && st.PrimaryLabel == "连接"
	})

	// PROBING -> working
	daemon.pushStatus(model.ClientStatus{State: model.ClientProbing})
	waitUntil(t, tt, "working tray variant", func() bool {
		st, ok := tray.latest()
		return ok && st.Variant == trayVariantWorking && st.PrimaryLabel == "断开连接"
	})

	// DIRECT -> connected
	daemon.pushStatus(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	waitUntil(t, tt, "connected tray variant", func() bool {
		st, ok := tray.latest()
		return ok && st.Variant == trayVariantConnected && st.StatusLabel == "已连接 · IPv6 直连"
	})

	// AUTH_REQUIRED -> attention + NeedsLogin
	daemon.pushStatus(model.ClientStatus{State: model.ClientAuthRequired})
	waitUntil(t, tt, "attention tray variant on auth required", func() bool {
		st, ok := tray.latest()
		return ok && st.Variant == trayVariantAttention && st.NeedsLogin && st.PrimaryLabel == "重新登录"
	})

	assertCleanTester(t, tt)
}

func TestWindowCloseToTrayAndExplicitQuit(t *testing.T) {
	t.Run("close hides to accessory and quit stops daemon started by us", func(t *testing.T) {
		daemon := newFakeDaemon(model.ClientStatus{State: model.ClientPaused})
		tray := &fakeTray{}
		host := &fakeWindowHost{}
		lc := &fakeDaemonLifecycle{startedByUs: true}

		a := newApp(nil, daemon)
		a.watchRetryDelay = 15 * time.Millisecond
		a.setTray(tray)
		a.setWindowHost(host)
		a.setDaemonLifecycle(lc)

		tt := ui.NewTester(a.view, 520, 500)

		waitUntil(t, tt, "initial status loaded", func() bool {
			return a.statusLoaded.Peek()
		})

		// Closing the window hides it, switches Dock to Accessory, and keeps watch alive.
		if prevented := a.handleWindowClose(); !prevented {
			t.Fatalf("expected close to be prevented and hidden to tray")
		}
		waitUntil(t, tt, "window hidden state", func() bool {
			return !a.windowVisible.Peek()
		})
		if host.lastPolicy() != mygo.ActivationPolicyAccessory {
			t.Fatalf("expected ActivationPolicyAccessory on close, got %q", host.lastPolicy())
		}
		if a.baseContext().Err() != nil {
			t.Fatalf("watch context must remain active while hidden in tray")
		}

		// Background watch still updates tray while window is hidden.
		daemon.pushStatus(model.ClientStatus{State: model.ClientLocal, Path: "local"})
		waitUntil(t, tt, "tray updates while hidden", func() bool {
			st, ok := tray.latest()
			return ok && st.Variant == trayVariantConnected && !st.WindowVisible
		})

		// Re-opening from tray restores Regular policy and shows window.
		a.showMainWindow()
		waitUntil(t, tt, "window visible again", func() bool {
			return a.windowVisible.Peek()
		})
		if host.lastPolicy() != mygo.ActivationPolicyRegular {
			t.Fatalf("expected ActivationPolicyRegular on show, got %q", host.lastPolicy())
		}

		// Explicit quit cancels watch, destroys tray, stops daemon started by us, and allows close.
		a.quit()
		if !a.isQuitting() {
			t.Fatalf("expected quitting=true")
		}
		if a.baseContext().Err() == nil {
			t.Fatalf("expected watch context to be canceled on quit")
		}
		if !tray.isDestroyed() {
			t.Fatalf("expected tray to be destroyed on quit")
		}
		if lc.stopCalls != 1 {
			t.Fatalf("expected StopIfStarted to be called once, got %d", lc.stopCalls)
		}
		if host.quits != 1 {
			t.Fatalf("expected RequestQuit to be called once, got %d", host.quits)
		}
		if prevented := a.handleWindowClose(); prevented {
			t.Fatalf("expected close to proceed when quitting")
		}

		assertCleanTester(t, tt)
	})

	t.Run("explicit quit preserves externally running daemon", func(t *testing.T) {
		daemon := newFakeDaemon(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
		tray := &fakeTray{}
		host := &fakeWindowHost{}
		lc := &fakeDaemonLifecycle{startedByUs: false}

		a := newApp(nil, daemon)
		a.setTray(tray)
		a.setWindowHost(host)
		a.setDaemonLifecycle(lc)

		tt := ui.NewTester(a.view, 520, 500)
		waitUntil(t, tt, "initial connected status", func() bool {
			return a.statusLoaded.Peek()
		})

		a.quit()
		if lc.stopCalls != 0 {
			t.Fatalf("expected externally started daemon NOT to be stopped, got stopCalls=%d", lc.stopCalls)
		}
		assertCleanTester(t, tt)
	})
}

type fakeAdminWindow struct {
	mu      sync.Mutex
	open    bool
	opened  []string
	closes  int
	openErr error
}

func (w *fakeAdminWindow) Open(targetURL string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.openErr != nil {
		return w.openErr
	}
	w.open = true
	w.opened = append(w.opened, targetURL)
	return nil
}

func (w *fakeAdminWindow) Close() {
	w.mu.Lock()
	w.open = false
	w.closes++
	w.mu.Unlock()
}

func (w *fakeAdminWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.open
}

func (w *fakeAdminWindow) lastOpened() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.opened) == 0 {
		return ""
	}
	return w.opened[len(w.opened)-1]
}

func TestValidateAdminURL(t *testing.T) {
	httpPrefix := "http" + "://"
	httpsPrefix := "https" + "://"

	valid := []string{
		httpPrefix + "127.0.0.1:43210/app/fncpn?fncpn_proxy=deadbeef",
		httpPrefix + "127.0.0.1:8080/app/fncpn/",
		httpPrefix + "127.0.0.1:12345",
	}
	for _, raw := range valid {
		if _, err := validateAdminURL(raw); err != nil {
			t.Fatalf("expected valid admin URL %q, got error: %v", raw, err)
		}
	}

	invalid := []string{
		"",
		httpsPrefix + "127.0.0.1:43210/app/fncpn",
		httpPrefix + "localhost:43210/app/fncpn",
		httpPrefix + "192.168.1.2:43210/app/fncpn",
		httpPrefix + "user:pass@127.0.0.1:43210/app/fncpn",
		httpPrefix + "127.0.0.1/app/fncpn",
		httpPrefix + "127.0.0.1:70000/app/fncpn",
		httpPrefix + "127.0.0.1:43210/other",
	}
	for _, raw := range invalid {
		if _, err := validateAdminURL(raw); err == nil {
			t.Fatalf("expected invalid admin URL %q to be rejected", raw)
		}
	}
}

func TestAdminProxyWebViewFlow(t *testing.T) {
	httpPrefix := "http" + "://"
	proxyURL := httpPrefix + "127.0.0.1:45123/app/fncpn?fncpn_proxy=0123456789abcdef"

	t.Run("happy path opens isolated webview and coordinates Dock policy", func(t *testing.T) {
		daemon := newFakeDaemon(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
		daemon.adminURL = proxyURL
		host := &fakeWindowHost{}
		adminWin := &fakeAdminWindow{}

		a := newApp(nil, daemon)
		a.setWindowHost(host)
		a.setAdminWindow(adminWin)

		tt := ui.NewTester(a.view, 520, 500)
		waitUntil(t, tt, "initial status loaded", func() bool {
			return a.statusLoaded.Peek()
		})

		// Click "打开管理后台" in main window
		if err := tt.Click("管理后台"); err != nil {
			t.Fatalf("click open admin: %v", err)
		}
		waitUntil(t, tt, "admin window opened", func() bool {
			return !a.busy.Peek() && adminWin.IsOpen()
		})
		if got := adminWin.lastOpened(); got != proxyURL {
			t.Fatalf("expected admin URL %q, got %q", proxyURL, got)
		}
		if host.lastPolicy() != mygo.ActivationPolicyRegular {
			t.Fatalf("expected ActivationPolicyRegular while admin window open, got %q", host.lastPolicy())
		}

		// Closing main window while admin window is still open keeps Dock Regular
		if prevented := a.handleWindowClose(); !prevented {
			t.Fatalf("expected main window close to hide")
		}
		waitUntil(t, tt, "main window hidden", func() bool {
			return !a.windowVisible.Peek()
		})
		if host.lastPolicy() != mygo.ActivationPolicyRegular {
			t.Fatalf("expected Regular policy to stay active while admin window is open, got %q", host.lastPolicy())
		}

		// Closing admin window while main window is hidden restores Accessory policy
		adminWin.Close()
		a.handleAdminClosed()
		waitUntil(t, tt, "accessory policy restored after admin close", func() bool {
			return host.lastPolicy() == mygo.ActivationPolicyAccessory
		})

		// Re-open via tray, then quit closes admin window too
		a.triggerAdminFromTray()
		waitUntil(t, tt, "admin reopened from tray", func() bool {
			return !a.busy.Peek() && adminWin.IsOpen()
		})
		a.quit()
		if adminWin.IsOpen() {
			t.Fatalf("expected admin window to close on quit")
		}

		assertCleanTester(t, tt)
	})

	t.Run("auth expired redirects to native login", func(t *testing.T) {
		daemon := newFakeDaemon(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
		daemon.adminErr = model.NewError(model.ErrorAuthRequired, "admin web session expired", false)
		host := &fakeWindowHost{}
		adminWin := &fakeAdminWindow{}

		a := newApp(nil, daemon)
		a.setWindowHost(host)
		a.setAdminWindow(adminWin)

		tt := ui.NewTester(a.view, 520, 500)
		defer a.stop()
		waitUntil(t, tt, "initial status loaded", func() bool {
			return a.statusLoaded.Peek()
		})

		if err := tt.Click("管理后台"); err != nil {
			t.Fatalf("click open admin: %v", err)
		}
		waitUntil(t, tt, "login shown on auth expired", func() bool {
			return !a.busy.Peek() && a.showLogin.Peek() && tt.HasText("管理后台登录已过期")
		})
		if adminWin.IsOpen() {
			t.Fatalf("admin window must not open on auth error")
		}
		assertCleanTester(t, tt)
	})

	t.Run("invalid non-loopback proxy URL is rejected", func(t *testing.T) {
		daemon := newFakeDaemon(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
		daemon.adminURL = httpPrefix + "10.0.0.5:45123/app/fncpn"
		host := &fakeWindowHost{}
		adminWin := &fakeAdminWindow{}

		a := newApp(nil, daemon)
		a.setWindowHost(host)
		a.setAdminWindow(adminWin)

		tt := ui.NewTester(a.view, 520, 500)
		defer a.stop()
		waitUntil(t, tt, "initial status loaded", func() bool {
			return a.statusLoaded.Peek()
		})

		if err := tt.Click("管理后台"); err != nil {
			t.Fatalf("click open admin: %v", err)
		}
		waitUntil(t, tt, "invalid url error banner", func() bool {
			return !a.busy.Peek() && tt.HasText("管理代理地址无效")
		})
		if adminWin.IsOpen() {
			t.Fatalf("admin window must not open on invalid URL")
		}
		assertCleanTester(t, tt)
	})
}


func TestLocalizationSwitchChineseAndEnglish(t *testing.T) {
	daemon := newFakeDaemon(model.ClientStatus{
		State: model.ClientDirect,
		Path:  "ipv6",
	})
	tray := &fakeTray{}

	a := newApp(nil, daemon)
	a.setTray(tray)

	tt := ui.NewTester(a.view, 520, 500)
	defer a.stop()

	waitUntil(t, tt, "chinese connected status", func() bool {
		return tt.HasText("已连接 · IPv6 直连") && tt.HasText("断开连接") && tt.HasText("管理后台")
	})

	// Switch to English dynamically (simulating system locale change).
	a.setLocale("en-US")
	tt.Frame()
	waitUntil(t, tt, "english connected status", func() bool {
		return tt.HasText("Connected · Direct IPv6") &&
			tt.HasText("Disconnect") &&
			tt.HasText("Administration") &&
			tt.HasText("Check again")
	})
	if st, ok := tray.latest(); !ok || st.PrimaryLabel != "Disconnect" || st.StatusLabel != "Connected · Direct IPv6" {
		t.Fatalf("tray did not switch to English: %+v", st)
	}

	// Switch back to Simplified Chinese.
	a.setLocale("zh-Hans-CN")
	tt.Frame()
	waitUntil(t, tt, "chinese restored", func() bool {
		return tt.HasText("已连接 · IPv6 直连") && tt.HasText("断开连接") && tt.HasText("重新检测")
	})
	if st, ok := tray.latest(); !ok || st.PrimaryLabel != "断开连接" {
		t.Fatalf("tray did not switch back to Chinese: %+v", st)
	}
	assertCleanTester(t, tt)
}

func TestDarkAndLightThemeFollowing(t *testing.T) {
	daemon := newFakeDaemon(model.ClientStatus{
		State: model.ClientDirect,
		Path:  "ipv6",
	})

	pixelLuma := func(tt *ui.Tester) float64 {
		img := tt.Image()
		c := img.RGBAAt(2, 2)
		return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	}

	// 1. Light default vs explicit Dark initial option.
	aLight := newApp(nil, daemon)
	ttLight := ui.NewTester(aLight.view, 520, 500)
	defer aLight.stop()
	waitUntil(t, ttLight, "light frame ready", func() bool { return aLight.statusLoaded.Peek() })
	lightLuma := pixelLuma(ttLight)

	aDark := newApp(nil, daemon)
	ttDark := ui.NewTesterWith(aDark.view, 520, 500, ui.TesterOptions{Dark: true})
	defer aDark.stop()
	waitUntil(t, ttDark, "dark frame ready", func() bool { return aDark.statusLoaded.Peek() })
	darkLuma := pixelLuma(ttDark)

	if lightLuma <= darkLuma+50 {
		t.Fatalf("expected light theme background luminance (%.1f) significantly higher than dark theme (%.1f)", lightLuma, darkLuma)
	}

	// 2. Runtime system appearance toggle on a single live view.
	ttLight.SetDark(true)
	ttLight.Frame()
	toggledDarkLuma := pixelLuma(ttLight)
	if toggledDarkLuma >= lightLuma-50 {
		t.Fatalf("SetDark(true) did not darken background: before=%.1f after=%.1f", lightLuma, toggledDarkLuma)
	}

	ttLight.SetDark(false)
	ttLight.Frame()
	toggledLightLuma := pixelLuma(ttLight)
	if toggledLightLuma <= toggledDarkLuma+50 {
		t.Fatalf("SetDark(false) did not restore light background: dark=%.1f light=%.1f", toggledDarkLuma, toggledLightLuma)
	}

	assertCleanTester(t, ttLight)
	assertCleanTester(t, ttDark)
}

func TestEmbeddedResourcesAndWindowsPipePath(t *testing.T) {
	// Embedded catalog must match localization/messages.json.
	embeddedCatalog, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatalf("loadEmbeddedCatalog: %v", err)
	}
	repoCatalog, err := loadLocalizationCatalog(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("loadLocalizationCatalog: %v", err)
	}
	if len(embeddedCatalog) != len(repoCatalog) {
		t.Fatalf("embedded catalog size %d != repo catalog size %d", len(embeddedCatalog), len(repoCatalog))
	}

	// Embedded tray icons must load all 4 variants even without repoRoot.
	icons := loadTrayIcons("")
	for _, variant := range []string{trayVariantConnected, trayVariantWorking, trayVariantAttention, trayVariantOffline} {
		if len(icons[variant]) == 0 {
			t.Fatalf("embedded tray icon missing for variant %q", variant)
		}
	}

	// Locale normalization.
	if got := normalizeLocale("en_US.UTF-8"); got != "en" {
		t.Fatalf("normalizeLocale(en_US.UTF-8) = %q, want en", got)
	}
	if got := normalizeLocale("zh-Hans-CN"); got != "zh-Hans" {
		t.Fatalf("normalizeLocale(zh-Hans-CN) = %q, want zh-Hans", got)
	}

	// Windows Named Pipe path matches apps/windows/main.cpp & internal/command/defaults_windows.go.
	if got, want := windowsClientPipePath(17), `\\.\pipe\FnCPN.Client.v1.17`; got != want {
		t.Fatalf("windowsClientPipePath(17) = %q, want %q", got, want)
	}
}
