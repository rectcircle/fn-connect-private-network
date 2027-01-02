package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/ui"
)

func loadLocalizationCatalog(repoRoot string) (map[string]string, error) {
	if repoRoot != "" {
		if raw, err := os.ReadFile(filepath.Join(repoRoot, "localization", "messages.json")); err == nil {
			var catalog map[string]string
			if err := json.Unmarshal(raw, &catalog); err == nil {
				return catalog, nil
			}
		}
	}
	return loadEmbeddedCatalog()
}

func resolveInitialLocale(explicitEnv string, systemPreferred []string, systemLocale string, posixEnvs ...string) string {
	if clean := strings.TrimSpace(explicitEnv); clean != "" {
		return normalizeLocale(clean)
	}
	for _, tag := range systemPreferred {
		if lang, ok := matchSupportedLocale(tag); ok {
			return lang
		}
	}
	if lang, ok := matchSupportedLocale(systemLocale); ok {
		return lang
	}
	for _, env := range posixEnvs {
		if lang, ok := matchSupportedLocale(env); ok {
			return lang
		}
	}
	return "zh-Hans"
}

func detectInitialLocale(systemLocale string, preferred ...string) string {
	return resolveInitialLocale(
		os.Getenv("FNCPN_LANG"),
		preferred,
		systemLocale,
		os.Getenv("LC_ALL"),
		os.Getenv("LC_MESSAGES"),
		os.Getenv("LANG"),
	)
}

func brandingIconPath(repoRoot string) string {
	return filepath.Join(repoRoot, "assets", "branding", "AppIcon.png")
}

const (
	mainWindowWidth         = 480
	mainWindowHeight        = 620
	mainWindowStateKey      = "main-480x620"
	settingsWindowWidth     = 860
	settingsWindowHeight    = 640
	settingsWindowMinWidth  = 780
	settingsWindowMinHeight = 580
)

func mainWindowOptions(launchBackground bool, stateKey string, content mygo.Content) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:           "FnCPN",
		Width:           mainWindowWidth,
		Height:          mainWindowHeight,
		MinWidth:        mainWindowWidth,
		MinHeight:       mainWindowHeight,
		MaxWidth:        mainWindowWidth,
		MaxHeight:       mainWindowHeight,
		DisableResize:     true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Hidden:            launchBackground,
		StateKey:        stateKey,
		Content:         content,
	}
}

func settingsWindowOptions(title, stateKey string, content mygo.Content) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title:     title,
		Width:     settingsWindowWidth,
		Height:    settingsWindowHeight,
		MinWidth:  settingsWindowMinWidth,
		MinHeight: settingsWindowMinHeight,
		StateKey:  stateKey,
		Content:   content,
	}
}

type mygoSettingsHost struct {
	mu  sync.Mutex
	win *mygo.Window
	a   *app
}

func (h *mygoSettingsHost) Open() {
	h.mu.Lock()
	if h.win != nil {
		win := h.win
		h.mu.Unlock()
		win.Show()
		win.Focus()
		return
	}
	h.mu.Unlock()

	stateKey := "settings"
	if os.Getenv("FNCPN_CLIENT_SOCKET") != "" {
		stateKey = ""
	}
	win := mygo.NewWindow(settingsWindowOptions(
		h.a.trPeek("设置")+" · FnCPN",
		stateKey,
		ui.View(h.a.settingsView),
	))
	if icon := loadEmbeddedAppIcon(); len(icon) > 0 {
		if err := win.SetIcon(icon); err != nil {
			appLogger().Warn("set window icon failed", "window", "settings", "err", err)
		}
	}
	h.mu.Lock()
	h.win = win
	h.mu.Unlock()
	win.OnClose(func(*mygo.CloseEvent) {
		h.mu.Lock()
		h.win = nil
		h.mu.Unlock()
		h.a.settings.cancelStreams()
	})
}

func (h *mygoSettingsHost) Close() {
	h.mu.Lock()
	win := h.win
	h.win = nil
	h.mu.Unlock()
	if win != nil {
		win.Close()
	}
}

func (h *mygoSettingsHost) FlushOccludedFrame() {
	h.mu.Lock()
	win := h.win
	h.mu.Unlock()
	flushOccludedWindowFrame(win)
}

func buildAppMenu(a *app) *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "FnCPN",
			Submenu: []*mygo.MenuItem{
				{
					ID:          "app-settings",
					Label:       a.trPeek("设置…"),
					Accelerator: "CmdOrCtrl+,",
					Click: func(*mygo.MenuItem, *mygo.Window) {
						a.openSettingsWindow()
					},
				},
				{Type: mygo.MenuItemSeparator},
				{
					ID:          "app-quit",
					Label:       a.trPeek("退出 FnCPN"),
					Accelerator: "CmdOrCtrl+Q",
					Click: func(*mygo.MenuItem, *mygo.Window) {
						a.quit()
					},
				},
			},
		},
		{
			Label: a.trPeek("编辑"),
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleUndo},
				{Role: mygo.RoleRedo},
				{Type: mygo.MenuItemSeparator},
				{Role: mygo.RoleCut, Label: a.trPeek("剪切")},
				{Role: mygo.RoleCopy, Label: a.trPeek("复制")},
				{Role: mygo.RolePaste, Label: a.trPeek("粘贴")},
				{Role: mygo.RoleSelectAll, Label: a.trPeek("全选")},
			},
		},
	})
}

func main() {
	repoRoot := filepath.Join("..", "..", "..")
	catalog, err := loadLocalizationCatalog(repoRoot)
	if err != nil {
		appLogger().Warn("localization catalog load failed; falling back to default strings", "err", err)
	}
	socketPath := defaultSocketPath()
	launchBackground, launchAuthURIs := parseLaunchArgs(os.Args[1:])

	if envLang := strings.TrimSpace(os.Getenv("FNCPN_LANG")); envLang != "" && strings.TrimSpace(os.Getenv("MYGO_LOCALE")) == "" {
		if err := os.Setenv("MYGO_LOCALE", normalizeLocale(envLang)); err != nil {
			appLogger().Warn("set MYGO_LOCALE failed", "err", err)
		}
	}
	mygo.App.SetLanguages("zh-Hans", "en")
	if err := mygo.App.RegisterURLScheme("fncpn"); err != nil {
		appLogger().Warn("register url scheme failed", "scheme", "fncpn", "err", err)
	}

	a := newApp(catalog, newIPCDaemonClient(socketPath))
	a.setLocale(detectInitialLocale(mygo.App.Locale(), mygo.App.PreferredLanguages()...))
	a.setDaemonLifecycle(newPlatformDaemonLifecycle(socketPath))
	a.setPlatformOps(newPlatformOps())

	host := newMyGoWindowHost(nil)
	a.setWindowHost(host)
	a.setAdminWindow(newMyGoAdminWindow(a.trPeek, a.handleAdminClosed, host.WindowPosition))
	a.setSettingsHost(&mygoSettingsHost{a: a})

	mygo.App.OnLocaleChanged(func(locale string) {
		if os.Getenv("FNCPN_LANG") != "" {
			return
		}
		a.postUI(func(*ui.Context) {
			a.setLocale(locale)
		})
	})

	mygo.App.OnOpenURL(func(rawURL string) {
		a.handleExternalAuthURI(rawURL)
	})

	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			a.showMainWindow()
		}
	})
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e != nil && e.SessionEnding {
			a.cleanupOnSessionEnding()
			return
		}
		a.cleanupOnQuit()
	})
	mygo.App.OnQuit(func() {
		a.cleanupOnQuit()
	})

	mygo.App.WhenReady(func() {
		a.setLocale(detectInitialLocale(mygo.App.Locale(), mygo.App.PreferredLanguages()...))
		if runtime.GOOS == "darwin" {
			mygo.App.SetMenu(buildAppMenu(a))
		}

		tray, err := newMyGoTrayController(repoRoot, a.trPeek, trayActions{
			onShowWindow:      a.showMainWindow,
			onPrimaryAction:   a.triggerPrimaryFromTray,
			onRetry:           a.triggerRetryFromTray,
			onOpenLogin:       a.triggerLoginFromTray,
			onOpenAdmin:       a.triggerAdminFromTray,
			onOpenSettings:    a.triggerSettingsFromTray,
			onToggleAutoStart: a.triggerAutoStartFromTray,
			onOpenDonate:      a.triggerDonateFromTray,
			onQuit:            a.quit,
		})
		if err != nil {
			appLogger().Error("mygo tray init failed", "err", err)
		} else {
			a.setTray(tray)
		}

		stateKey := mainWindowStateKey
		if os.Getenv("FNCPN_CLIENT_SOCKET") != "" {
			stateKey = ""
		}
		win := mygo.NewWindow(mainWindowOptions(launchBackground, stateKey, ui.View(a.view)))
		if icon := loadEmbeddedAppIcon(); len(icon) > 0 {
			if err := win.SetIcon(icon); err != nil {
				appLogger().Warn("set window icon failed", "window", "main", "err", err)
			}
		}
		host.setWindow(win)
		if launchBackground {
			host.SetActivationPolicy(mygo.ActivationPolicyAccessory)
			a.windowVisible.Set(false)
		}
		win.OnFocus(func() {
			a.postUI(func(c *ui.Context) {
				if c != nil {
					a.refresh(c)
				}
			})
		})
		win.OnClose(func(e *mygo.CloseEvent) {
			if a.handleWindowClose() {
				e.PreventDefault()
			}
		})

		appLogger().Info("mygo app ready", "background", launchBackground, "locale", a.lang.Peek(), "launch_auth_uris", len(launchAuthURIs))
		for _, uri := range launchAuthURIs {
			a.handleExternalAuthURI(uri)
		}
	})

	if err := mygo.App.Run(); err != nil {
		appLogger().Error("mygo app run failed", "err", err)
		os.Exit(1)
	}
}
