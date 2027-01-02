package main

import (
	"os"
	"sync"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
	"github.com/egoist/mygo/ui"
)

// TestMain keeps the default unit-test runner unchanged unless
// FNCPN_FAKE_DESKTOP=1 is set to enable mygo's in-process fake desktop
// (required for real mygo.Window position/size assertions).
func TestMain(m *testing.M) {
	if os.Getenv("FNCPN_FAKE_DESKTOP") == "1" {
		os.Exit(apptest.Run(m))
	}
	os.Exit(m.Run())
}

const fakeDesktopAdminProxyURL = "http" + "://" + "127.0.0.1:45123/app/fncpn?fncpn_proxy=0123456789abcdef"

var fakeDesktopSeedAdminState = mygo.WindowState{X: 600, Y: 100, Width: 700, Height: 550}

type fakeDesktopStateStore struct {
	mu     sync.Mutex
	states map[string]mygo.WindowState
}

func (s *fakeDesktopStateStore) LoadWindowStates() (map[string]mygo.WindowState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]mygo.WindowState, len(s.states))
	for k, v := range s.states {
		out[k] = v
	}
	return out, nil
}

func (s *fakeDesktopStateStore) SaveWindowStates(map[string]mygo.WindowState) error {
	return nil
}

var fakeDesktopStore = &fakeDesktopStateStore{
	states: map[string]mygo.WindowState{"admin": fakeDesktopSeedAdminState},
}

func requireFakeDesktop(t *testing.T) {
	t.Helper()
	if os.Getenv("FNCPN_FAKE_DESKTOP") != "1" {
		t.Skip("fake-desktop window positioning test requires FNCPN_FAKE_DESKTOP=1")
	}
}

type fakeDesktopAdminStack struct {
	app      *app
	tt       *ui.Tester
	mainWin  *mygo.Window
	host     *mygoWindowHost
	adminWin *mygoAdminWindow
}

func newFakeDesktopAdminStack(t *testing.T, mainX, mainY int) *fakeDesktopAdminStack {
	t.Helper()
	apptest.Reset()
	mygo.App.SetWindowStateStore(fakeDesktopStore)

	daemon := expfbConnectedBackend()
	daemon.diagnostics.Administrator = true
	daemon.adminURL = fakeDesktopAdminProxyURL
	a := newApp(nil, daemon)
	a.setPlatformOps(&fakePlatformOps{})
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	waitUntil(t, tt, "connected main loaded", func() bool {
		return a.statusLoaded.Peek() && tt.HasText("已连接 · IPv6 直连")
	})

	opts := mainWindowOptions(false, "", nil)
	opts.Position = &mygo.Point{X: mainX, Y: mainY}
	mainWin := mygo.NewWindow(opts)
	host := newMyGoWindowHost(nil)
	host.setWindow(mainWin)

	adminWin := newMyGoAdminWindow(a.trPeek, a.handleAdminClosed, host.WindowPosition)
	a.setAdminWindow(adminWin)
	return &fakeDesktopAdminStack{app: a, tt: tt, mainWin: mainWin, host: host, adminWin: adminWin}
}

func (st *fakeDesktopAdminStack) clickAdmin(t *testing.T) *mygo.Window {
	t.Helper()
	before := len(apptest.Windows())
	if err := st.tt.Click("管理后台"); err != nil {
		t.Fatalf("click 管理后台: %v", err)
	}
	waitUntil(t, st.tt, "admin window opened", func() bool {
		return !st.app.busy.Peek() && st.adminWin.IsOpen()
	})
	windows := apptest.Windows()
	if len(windows) != before+1 {
		t.Fatalf("expected 1 new window, got %d", len(windows)-before)
	}
	return windows[len(windows)-1]
}

func (st *fakeDesktopAdminStack) close() {
	st.adminWin.Close()
	st.mainWin.Close()
	st.app.stop()
}

func TestAdminWindowFakeDesktopOpensAtMainOrigin(t *testing.T) {
	requireFakeDesktop(t)
	st := newFakeDesktopAdminStack(t, 320, 180)
	defer st.close()

	x, y, ok := st.host.WindowPosition()
	if !ok || x != 320 || y != 180 {
		t.Fatalf("host.WindowPosition = (%d,%d,%v), want (320,180,true)", x, y, ok)
	}

	admin := st.clickAdmin(t)
	gotX, gotY := admin.Position()
	if gotX != 320 || gotY != 180 {
		t.Fatalf("admin window origin = (%d,%d), want (320,180)", gotX, gotY)
	}
	if b := admin.Bounds(); b.Width != 1000 || b.Height != 720 {
		t.Fatalf("admin window size = %dx%d, want 1000x720", b.Width, b.Height)
	}
	assertCleanTester(t, st.tt)
}

func TestAdminWindowFakeDesktopFollowsMovedMainNotPersistedState(t *testing.T) {
	requireFakeDesktop(t)
	st := newFakeDesktopAdminStack(t, 320, 180)
	defer st.close()

	first := st.clickAdmin(t)
	if fx, fy := first.Position(); fx != 320 || fy != 180 {
		t.Fatalf("first admin open = (%d,%d), want (320,180)", fx, fy)
	}
	st.adminWin.Close()

	st.mainWin.SetPosition(500, 120)
	second := st.clickAdmin(t)
	sx, sy := second.Position()
	if sx != 500 || sy != 120 {
		t.Fatalf("admin window after move = (%d,%d), want (500,120)", sx, sy)
	}

	// Contrast: unanchored admin window restores persisted StateKey="admin".
	unanchored := newMyGoAdminWindow(st.app.trPeek, nil)
	defer unanchored.Close()
	if err := unanchored.Open(fakeDesktopAdminProxyURL); err != nil {
		t.Fatalf("unanchored admin Open: %v", err)
	}
	windows := apptest.Windows()
	contrast := windows[len(windows)-1]
	cx, cy := contrast.Position()
	if cx != fakeDesktopSeedAdminState.X || cy != fakeDesktopSeedAdminState.Y {
		t.Fatalf("unanchored admin position = (%d,%d), want persisted (%d,%d)",
			cx, cy, fakeDesktopSeedAdminState.X, fakeDesktopSeedAdminState.Y)
	}
	assertCleanTester(t, st.tt)
}

func TestMainWindowZeroOuterScrollAndAdminFooter(t *testing.T) {
	b := expfbConnectedBackend()
	b.diagnostics.Administrator = true
	a, tt, _ := expfbNewMain(t, b)
	defer a.stop()
	waitUntil(t, tt, "connected main loaded", func() bool {
		return a.statusLoaded.Peek() && tt.HasText("已连接 · IPv6 直连")
	})

	hero, okHero := tt.Find("已连接 · IPv6 直连")
	if !okHero {
		t.Fatalf("status hero missing")
	}
	adminBtn, okAdmin := tt.Find("管理后台")
	if !okAdmin {
		t.Fatalf("footer 管理后台 entry missing")
	}
	if adminBtn.X < 0 || adminBtn.Y < 0 || adminBtn.X+adminBtn.W > float32(mainWindowWidth) || adminBtn.Y+adminBtn.H > float32(mainWindowHeight) {
		t.Fatalf("管理后台 button overflows main window: %+v", adminBtn)
	}

	tt.Scroll(ui.Point{X: hero.X + hero.W/2, Y: hero.Y + 4}, 0, 160)
	tt.Frame()
	heroAfter, _ := tt.Find("已连接 · IPv6 直连")
	if d := heroAfter.Y - hero.Y; d > 2 || d < -2 {
		t.Fatalf("outer scroll must not move hero, delta=%.1f", d)
	}
	assertCleanTester(t, tt)
}
