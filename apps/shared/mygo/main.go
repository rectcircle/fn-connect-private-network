package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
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

// resolveInitialLocale determines the active UI locale ("zh-Hans" or "en")
// with strict precedence:
//  1. explicitEnv (FNCPN_LANG) when non-empty
//  2. systemPreferred (OS preferred language list, e.g. mygo.App.PreferredLanguages())
//  3. systemLocale (e.g. mygo.App.Locale())
//  4. posixEnvs (LC_ALL, LC_MESSAGES, LANG)
//  5. fallback "zh-Hans"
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

var (
	pageStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(20),
		s.Gap(14),
		s.Background(s.Palette.Background),
	)
	headerStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
	)
	cardStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(16),
		s.Gap(10),
		s.Radius(10),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)
	errorBannerStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Radius(8),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Danger),
	)
	infoBannerStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Radius(8),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Accent),
	)
	titleStyle    = s.Of(s.FontSize(20), s.FontWeight(s.Bold))
	statusStyle   = s.Of(s.FontSize(18), s.FontWeight(s.Bold))
	sectionTitle  = s.Of(s.FontSize(15), s.FontWeight(s.Semibold))
	mutedStyle    = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	dangerStyle   = s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger))
	kvRowStyle    = s.Of(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8))
	kvLabelStyle  = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	kvValueStyle  = s.Of(s.FontSize(13))
	fieldColStyle = s.Of(s.Width(s.Fill), s.Gap(4))
	inputFill     = s.Of(s.Width(s.Fill))
)

func (a *app) view() {
	c := ui.Current()
	a.start(c)
	ui.OnCleanup(a.stop)

	// Sync external menu bar tray whenever status, reachability, busy, window visibility, or locale changes.
	ui.Effect(func() {
		_ = a.lang.Get()
		st := a.status.Get()
		reachable := a.daemonReachable.Get()
		busy := a.busy.Get()
		visible := a.windowVisible.Get()

		a.mu.Lock()
		tray := a.tray
		a.mu.Unlock()
		if tray != nil {
			tray.Apply(a.currentTrayState(st, reachable, busy, visible))
		}
	})

	ui.Column().Style(pageStyle).Children(func() {
		// Header bar
		ui.Row().Style(headerStyle).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text("FnCPN").Style(titleStyle)
				ui.Text(version.Current).Style(mutedStyle)
			})
			ui.Show(func() bool { return !a.showLogin.Get() }, func() {
				ui.Button(a.trFn("重新登录")).
					Disabled(func() bool { return a.busy.Get() }).
					OnClick(func() { a.openLogin(c, false) })
			})
		})

		// Daemon error banner (if any)
		ui.Show(func() bool { return a.daemonError.Get() != "" }, func() {
			ui.Column().Style(errorBannerStyle).Children(func() {
				ui.Text(a.daemonError).Style(dangerStyle)
			})
		})

		// Admin notice banner (if any)
		ui.Show(func() bool { return a.adminNotice.Get() != "" }, func() {
			ui.Row().Style(infoBannerStyle, s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				ui.Text(a.adminNotice).Style(mutedStyle)
				ui.Button(a.trFn("关闭")).OnClick(func() { a.adminNotice.Set("") })
			})
		})

		// Main status panel
		ui.Show(func() bool { return !a.showLogin.Get() }, func() {
			a.mainPanelView(c)
		})

		// Native login panel (FNID + credentials + access code / 2FA challenge)
		ui.Show(func() bool { return a.showLogin.Get() }, func() {
			a.loginPanelView(c)
		})
	})
}

func (a *app) mainPanelView(c *ui.Context) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		// Status summary card
		ui.Column().Style(cardStyle).Children(func() {
			ui.Text(func() string {
				return a.statusTitle(a.status.Get())
			}).Style(statusStyle)

			ui.Text(func() string {
				diag := a.diagnostics.Get()
				if diag.FNID == "" && diag.Username == "" {
					return a.tr("尚未设置")
				}
				if diag.Username != "" && diag.FNID != "" {
					return diag.Username + " @ " + diag.FNID
				}
				if diag.FNID != "" {
					return diag.FNID
				}
				return diag.Username
			}).Style(mutedStyle)

			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				kvRow(a.trFn("网络链路"), func() string { return a.pathLabel(a.status.Get().Path) })
				kvRow(a.trFn("隧道地址"), func() string {
					if v := a.diagnostics.Get().ClientAddress; v != "" {
						return v
					}
					return "—"
				})
				kvRow(func() string { return "NAS IP" }, func() string {
					if v := a.diagnostics.Get().NASAddress; v != "" {
						return v
					}
					return "—"
				})
				kvRow(a.trFn("网络接口"), func() string { return formatInterface(a.status.Get()) })
				kvRow(a.trFn("最近握手"), func() string { return formatHandshake(a.status.Get()) })
				kvRow(func() string { return "DNS" }, func() string { return formatDNS(a.status.Get()) })
			})

			ui.Show(func() bool { return a.status.Get().LastError != nil }, func() {
				ui.Text(func() string {
					if err := a.status.Get().LastError; err != nil {
						return describeError(err, a.tr)
					}
					return ""
				}).Style(dangerStyle)
			})
		})

		// Action buttons row
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.PrimaryButton(func() string {
				return a.primaryActionLabel(a.status.Get())
			}).Disabled(func() bool {
				return a.busy.Get() || !a.daemonReachable.Get()
			}).OnClick(func() {
				a.primaryAction(c)
			})

			ui.Button(a.trFn("重新检测")).
				Disabled(func() bool { return a.busy.Get() || !a.daemonReachable.Get() }).
				OnClick(func() { a.runCommand(c, client.MethodRetry) })

			ui.Button(a.trFn("刷新")).
				Disabled(func() bool { return a.busy.Get() }).
				OnClick(func() { a.refresh(c) })

			ui.Button(a.trFn("管理后台")).
				Disabled(func() bool { return a.busy.Get() || !a.daemonReachable.Get() }).
				OnClick(func() { a.openAdmin(c) })
		})
	})
}

func (a *app) loginPanelView(c *ui.Context) {
	ui.Column().Style(cardStyle).Children(func() {
		ui.Text(a.trFn("登录并连接")).Style(sectionTitle)

		ui.Show(func() bool { return a.loginMessage.Get() != "" }, func() {
			ui.Text(a.loginMessage).Style(dangerStyle)
		})

		ui.Column().Style(fieldColStyle).Children(func() {
			ui.Text("FN Connect ID").Style(kvLabelStyle)
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.TextInput(a.fnID).
					Placeholder(a.trPeek("例如 home-nas")).
					Label("FN Connect ID").
					Style(s.Grow(1))
				ui.Button(a.trFn("自动检测")).
					Disabled(func() bool { return a.busy.Get() || a.detectingAccessCode.Get() }).
					OnClick(func() { a.detectAccessCodeAction(c) })
			})
		})

		ui.Column().Style(fieldColStyle).Children(func() {
			ui.Text(a.trFn("用户名")).Style(kvLabelStyle)
			ui.TextInput(a.username).
				Placeholder(a.trPeek("fnOS 用户名")).
				Label(a.trPeek("用户名")).
				Style(inputFill)
		})

		ui.Column().Style(fieldColStyle).Children(func() {
			ui.Text(a.trFn("密码")).Style(kvLabelStyle)
			ui.TextInput(a.password).
				Password(true).
				Placeholder(a.trPeek("fnOS 密码")).
				OnSubmit(func() { a.submitLogin(c) }).
				Label(a.trPeek("密码")).
				Style(inputFill)
		})

		// Conditional Access Code input
		ui.Show(func() bool { return a.needAccessCode.Get() }, func() {
			ui.Column().Style(fieldColStyle).Children(func() {
				ui.Text(a.trFn("访问码")).Style(kvLabelStyle)
				ui.TextInput(a.accessCode).
					Password(true).
					Placeholder(a.trPeek("fnOS 访问码")).
					OnSubmit(func() { a.submitLogin(c) }).
					Label(a.trPeek("访问码")).
					Style(inputFill)
			})
		})

		// Conditional 2FA OTP + Trust Device
		ui.Show(func() bool { return a.needTwofa.Get() }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Column().Style(fieldColStyle).Children(func() {
					ui.Text(a.trFn("验证码")).Style(kvLabelStyle)
					ui.TextInput(a.twofaCode).
						Placeholder(a.trPeek("6 位 OTP")).
						OnSubmit(func() { a.submitLogin(c) }).
						Label(a.trPeek("验证码")).
						Style(inputFill)
				})
				ui.Checkbox(a.trustDevice, a.trPeek("信任此设备"))
			})
		})

		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.PrimaryButton(a.trFn("登录并连接")).
				Disabled(func() bool { return a.busy.Get() || !a.daemonReachable.Get() }).
				OnClick(func() { a.submitLogin(c) })

			ui.Button(a.trFn("取消")).
				Disabled(func() bool { return a.busy.Get() }).
				OnClick(func() { a.cancelLogin(c) })
		})
	})
}

func kvRow(label func() string, value func() string) {
	ui.Row().Style(kvRowStyle).Children(func() {
		ui.Text(label).Style(kvLabelStyle)
		ui.Text(value).Style(kvValueStyle)
	})
}

func main() {
	repoRoot := filepath.Join("..", "..", "..")
	catalog, _ := loadLocalizationCatalog(repoRoot)
	socketPath := defaultSocketPath()
	// Declare supported app languages so mygo.App.Locale() and native menus
	// resolve against OS PreferredLanguages() instead of defaulting to "en".
	mygo.App.SetLanguages("zh-Hans", "en")

	a := newApp(catalog, newIPCDaemonClient(socketPath))
	a.setLocale(detectInitialLocale(mygo.App.Locale(), mygo.App.PreferredLanguages()...))
	a.setDaemonLifecycle(newPlatformDaemonLifecycle(socketPath))

	host := newMyGoWindowHost(nil)
	a.setWindowHost(host)
	a.setAdminWindow(newMyGoAdminWindow(a.trPeek, a.handleAdminClosed))

	// Follow system locale changes dynamically.
	mygo.App.OnLocaleChanged(func(locale string) {
		if os.Getenv("FNCPN_LANG") != "" {
			return
		}
		a.postUI(func(*ui.Context) {
			a.setLocale(locale)
		})
	})

	// Keep the app alive in the menu bar when the main window is hidden/closed.
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			a.showMainWindow()
		}
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.cleanupOnQuit()
	})
	mygo.App.OnQuit(func() {
		a.cleanupOnQuit()
	})

	mygo.App.WhenReady(func() {
		// Re-sync locale once MyGo has finished startLocale() on the main
		// thread so tray menu, main window, and banners share one consistent
		// language before any UI surface is constructed.
		a.setLocale(detectInitialLocale(mygo.App.Locale(), mygo.App.PreferredLanguages()...))

		tray, err := newMyGoTrayController(repoRoot, a.trPeek, trayActions{
			onShowWindow:    a.showMainWindow,
			onPrimaryAction: a.triggerPrimaryFromTray,
			onOpenLogin:     a.triggerLoginFromTray,
			onOpenAdmin:     a.triggerAdminFromTray,
			onQuit:          a.quit,
		})
		if err != nil {
			log.Printf("mygo tray init failed: %v", err)
		} else {
			a.setTray(tray)
		}

		stateKey := "main"
		if os.Getenv("FNCPN_CLIENT_SOCKET") != "" {
			// Isolated test instances should not inherit saved off-screen or
			// secondary-display window coordinates from prior sessions.
			stateKey = ""
		}
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     "FnCPN",
			Width:     520,
			Height:    500,
			MinWidth:  400,
			MinHeight: 380,
			StateKey:  stateKey,
			Content:   ui.View(a.view),
		})
		host.setWindow(win)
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
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
