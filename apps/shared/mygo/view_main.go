package main

import (
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

func (a *app) view() {
	c := ui.Current()
	a.start(c)
	ui.OnCleanup(a.stop)

	// Sync external menu bar tray whenever status, diagnostics, reachability, busy, window visibility, auto-start, or locale changes.
	ui.Effect(func() {
		_ = a.lang.Get()
		st := a.status.Get()
		diag := a.diagnostics.Get()
		reachable := a.daemonReachable.Get()
		busy := a.busy.Get()
		visible := a.windowVisible.Get()
		autoStart := a.settings.autoStart.Get()

		a.mu.Lock()
		tray := a.tray
		a.mu.Unlock()
		if tray != nil {
			tray.Apply(a.currentTrayState(st, diag, reachable, busy, visible, autoStart))
		}
	})

	ui.Column().Style(styleWindowShell).Children(func() {
		// 1. Header Bar
		ui.Row().Style(styleHeaderBar).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
				ui.Text("FnCPN").Style(stylePageTitle)
				ui.Badge(version.Current)
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
				ui.Show(func() bool { return !a.showLogin.Get() }, func() {
					ui.Button(a.trFn("设置")).
						Style(styleCompactBtn).
						OnClick(func() { a.openSettingsWindow() })
				})
			})
		})

		// 2. Scrollable Body
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(styleMainScroll).Children(func() {
				// Toast banner
				ui.Show(func() bool { return a.toastMessage.Get() != "" }, func() {
					uiBanner(toneSuccess, a.toastMessage, func() {
						ui.Button(a.trFn("关闭")).Style(styleCompactBtn).OnClick(func() {
							a.toastMessage.Set("")
						})
					})
				})

				// Version-incompatible upgrade banner
				ui.Show(func() bool { return isVersionIncompatibleError(a.status.Get().LastError) }, func() {
					uiBanner(toneWarning, func() string {
						return versionUpgradeHint(a.status.Get().LastError, a.tr)
					}, func() {
						ui.Button(a.trFn("下载新版")).Style(styleCompactBtn).OnClick(func() {
							a.openWebsiteURL()
						})
					})
				})

				// Daemon error banner
				ui.Show(func() bool { return a.daemonError.Get() != "" }, func() {
					uiBanner(toneDanger, a.daemonError, func() {
						ui.Button(a.trFn("刷新")).Style(styleCompactBtn).OnClick(func() {
							a.refresh(c)
						})
					})
				})

				// Admin notice banner
				ui.Show(func() bool { return a.adminNotice.Get() != "" }, func() {
					uiBanner(toneAccent, a.adminNotice, func() {
						ui.Button(a.trFn("关闭")).Style(styleCompactBtn).OnClick(func() {
							a.adminNotice.Set("")
						})
					})
				})

				// Main Status View vs Login View
				ui.Show(func() bool { return !a.showLogin.Get() }, func() {
					a.mainPanelView(c)
				})
				ui.Show(func() bool { return a.showLogin.Get() }, func() {
					a.loginPanelView(c)
				})
			})
		})

		// 3. Footer Bar
		ui.Row().Style(styleFooterBar).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
				ui.Show(func() bool { return !a.showLogin.Get() }, func() {
					ui.Button(a.trFn("更换 NAS")).
						Style(styleCompactBtn).
						Disabled(func() bool { return a.busy.Get() }).
						OnClick(func() { a.changeServer(c) })
				})
				ui.Show(func() bool { return !a.showLogin.Get() && a.diagnostics.Get().Administrator }, func() {
					ui.Button(a.trFn("管理后台")).
						Style(styleCompactBtn).
						Disabled(func() bool { return a.busy.Get() || !a.daemonReachable.Get() }).
						OnClick(func() { a.openAdmin(c) })
				})
				ui.Button(a.trFn("打开日志")).
					Style(styleCompactBtn).
					OnClick(func() { a.openLogsDir() })
			})
			ui.Button(a.trFn("退出")).
				Style(styleCompactBtn).
				OnClick(func() { a.quit() })
		})

		// Admin Auth Expired Confirmation Dialog
		ui.AlertDialog(
			a.adminAuthDialogOpen,
			a.trFn("管理后台登录已过期"),
			a.trFn("管理后台会话已失效，是否立即重新登录？"),
			ui.AlertButton{
				Label: a.trPeek("取消"),
				OnClick: func() {
					a.adminAuthDialogOpen.Set(false)
				},
			},
			ui.AlertButton{
				Label: a.trPeek("前往登录"),
				OnClick: func() {
					a.adminAuthDialogOpen.Set(false)
					a.openLogin(c, false)
					a.loginMessage.Set(a.trPeek("管理后台登录已过期"))
				},
			},
		)
	})
}

func (a *app) mainPanelView(c *ui.Context) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
		// Hero Status Card
		uiCard(func() {
			uiStatusBadge(
				func() semanticTone { return statusSemanticTone(a.status.Get(), a.daemonReachable.Get()) },
				func() string { return a.statusTitle(a.status.Get()) },
				func() bool {
					st := a.status.Get().State
					return a.busy.Get() || st == model.ClientProbing || st == model.ClientAuthorizing || st == model.ClientReconnecting
				},
			)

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
			}).Style(styleCaption)

			ui.Show(func() bool { return a.status.Get().LastError != nil && !isVersionIncompatibleError(a.status.Get().LastError) }, func() {
				ui.Text(func() string {
					if err := a.status.Get().LastError; err != nil {
						return describeError(err, a.tr)
					}
					return ""
				}).Style(styleDangerTxt)
			})

			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
				ui.PrimaryButton(func() string {
					return a.primaryActionLabel(a.status.Get())
				}).
					Style(stylePrimaryBtn).
					Disabled(func() bool { return a.busy.Get() || !a.daemonReachable.Get() }).
					OnClick(func() { a.primaryAction(c) })

				ui.Button(a.trFn("重新检测")).
					Style(styleSecondaryBtn).
					Disabled(func() bool { return a.busy.Get() || !a.daemonReachable.Get() }).
					OnClick(func() { a.runCommand(c, client.MethodRetry) })

				ui.Show(func() bool {
					return isConnectedState(a.status.Get().State) && a.diagnostics.Get().NASAddress != ""
				}, func() {
					ui.Button(a.trFn("打开 NAS")).
						Style(styleSecondaryBtn).
						OnClick(func() { a.openNASInBrowser() })
				})
			})
		})

		// Connection Details Card (8 KV rows)
		uiCard(func() {
			uiSectionHeader(a.trFn("连接详情"), func() {
				ui.Button(a.trFn("刷新")).
					Style(styleCompactBtn).
					Disabled(func() bool { return a.busy.Get() }).
					OnClick(func() { a.refresh(c) })
			})

			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				uiKVRow(a.trFn("网络链路"), func() string { return a.pathLabel(a.status.Get().Path) }, false)
				uiKVRow(a.trFn("直连检测"), func() string { return formatDirectSummary(a.diagnostics.Get().Direct, a.tr) }, false)
				uiKVRow(a.trFn("隧道地址"), func() string {
					if v := a.diagnostics.Get().ClientAddress; v != "" {
						return v
					}
					return "—"
				}, true)
				uiKVRow(func() string { return "NAS IP" }, func() string {
					if v := a.diagnostics.Get().NASAddress; v != "" {
						return v
					}
					return "—"
				}, true)
				uiKVRow(a.trFn("网络接口"), func() string { return formatInterface(a.status.Get()) }, true)
				uiKVRow(a.trFn("最近握手"), func() string { return formatHandshake(a.status.Get()) }, true)
				uiKVRow(func() string { return "DNS" }, func() string { return formatDNS(a.status.Get()) }, true, func() {
					ui.Show(func() bool { return a.status.Get().DNS.Suffix != "" }, func() {
						ui.Button(a.trFn("复制")).
							Style(styleCompactBtn).
							OnClick(func() { a.copyDNSSuffix() })
					})
				})
				uiKVRow(a.trFn("特权服务"), func() string { return formatPrivilegedStatus(a.diagnostics.Get(), a.tr) }, false, func() {
					ui.Show(func() bool {
						d := a.diagnostics.Get()
						return runtime.GOOS == "windows" && !d.PrivilegedActive
					}, func() {
						ui.Button(a.trFn("修复服务")).
							Style(styleCompactBtn).
							OnClick(func() { a.repairPrivilegedService(c) })
					})
				})
			})
		})

		// Diagnostics Collapsible Card
		uiCard(func() {
			ui.Collapsible(a.trPeek("诊断详情"), a.diagnosticsExpanded, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(spaceSM)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
						ui.Button(a.trFn("复制诊断信息")).
							Style(styleCompactBtn).
							OnClick(func() { a.copyDiagnostics() })
					})
					ui.Column().Style(styleMonoBox).Children(func() {
						ui.Text(func() string {
							return formatDiagnosticsJSON(a.diagnostics.Get(), a.daemonError.Get())
						}).Style(styleMono)
					})
				})
			})
		})
	})
}
