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

	ui.Column().Style(styleNativeShell).Children(func() {
		// 1. Fixed Main Body (no outer main-window scrollbar; diagnostics box scrolls internally)
		ui.Column().Style(styleNativeBody).Children(func() {
			// Brand Header: 38×38 App Icon + FnCPN + v1.2.0
			uiNativeBrandHeader(version.Current)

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

			// Daemon error banner: only shown on the login view where the diagnostics box is absent.
			// On the main status view, daemon/operation errors route into the diagnostics box (matching legacy FnCPNApp.swift).
			ui.Show(func() bool { return a.showLogin.Get() && a.daemonError.Get() != "" }, func() {
				uiBanner(toneDanger, a.daemonError, func() {
					ui.Button(a.trFn("刷新")).Style(styleCompactBtn).OnClick(func() {
						a.refreshManual(c)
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

		// 2. Footer Utility Bar (Option A: left = Change NAS / Admin; right = inline feedback + icon-only Copy / Open Logs / Refresh + Quit)
		ui.Row().Style(styleNativeFooter).Children(func() {
			ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Show(func() bool { return !a.showLogin.Get() }, func() {
					uiLabeledIconButton(
						iconSwap,
						a.trFn("更换 NAS"),
						a.trFn("更换 NAS"),
						false,
						func() bool { return a.busy.Get() },
						func() { a.changeServer(c) },
						styleNativeFooterBtn,
					)
				})
				ui.Show(func() bool { return !a.showLogin.Get() && a.diagnostics.Get().Administrator }, func() {
					uiLabeledIconButton(
						iconGlobe,
						a.trFn("管理后台"),
						a.trFn("在浏览器中打开管理后台"),
						false,
						func() bool { return a.busy.Get() || !a.daemonReachable.Get() },
						func() { a.openAdmin(c) },
						styleNativeFooterBtn,
					)
				})
			})
			ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Show(func() bool { return a.footerFeedback.Get() != "" }, func() {
					ui.Text(a.footerFeedback).Style(styleCaption)
				})
				ui.Show(func() bool { return !a.showLogin.Get() }, func() {
					uiIconButton(
						iconCopy,
						a.trFn("复制诊断"),
						a.trFn("复制诊断信息"),
						styleNativeFooterIconBtn,
						14,
						nil,
						func() { a.copyDiagnostics() },
					)
				})
				uiIconButton(
					iconFolder,
					a.trFn("打开日志"),
					a.trFn("打开日志"),
					styleNativeFooterIconBtn,
					14,
					nil,
					func() { a.openLogsDir() },
				)
				ui.Show(func() bool { return !a.showLogin.Get() }, func() {
					uiIconButton(
						iconRefresh,
						a.trFn("刷新"),
						a.trFn("刷新状态"),
						styleNativeFooterIconBtn,
						14,
						func() bool { return a.busy.Get() },
						func() { a.refreshManual(c) },
					)
				})
				uiLabeledIconButton(
					iconPower,
					a.trFn("退出"),
					a.trFn("停止连接并退出"),
					false,
					nil,
					func() { a.quit() },
					styleNativeFooterBtn,
				)
			})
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
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(10)).Children(func() {
		// Identity & Semantic Status Hero
		ui.Column().Style(s.Width(s.Fill), s.Shrink(0), s.Gap(4)).Children(func() {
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
			}).Style(styleNativeIdentity)

			uiNativeStatusHero(
				func() semanticTone { return statusSemanticTone(a.status.Get(), a.daemonReachable.Get()) },
				func() string { return a.statusTitle(a.status.Get()) },
				func() bool {
					st := a.status.Get().State
					return a.busy.Get() || st == model.ClientProbing || st == model.ClientAuthorizing || st == model.ClientReconnecting
				},
			)
		})

		// Core Network Parameters: Left-Aligned Fixed-Column (104px) KV List
		ui.Column().Style(s.Width(s.Fill), s.Shrink(0), s.Gap(6)).Children(func() {
			uiNativeKVRow(a.trFn("网络链路"), func() string { return a.pathLabel(a.status.Get().Path) }, false)
			uiNativeKVRow(a.trFn("隧道地址"), func() string {
				if v := a.diagnostics.Get().ClientAddress; v != "" {
					return v
				}
				return "—"
			}, true)
			uiNativeKVRow(a.trFn("网络接口"), func() string { return formatInterface(a.status.Get()) }, true)
			uiNativeKVRow(a.trFn("最近握手"), func() string { return formatHandshake(a.status.Get()) }, true)
			uiNativeKVRow(func() string { return "DNS" }, func() string { return formatDNS(a.status.Get(), a.tr) }, true, func() {
				ui.Show(func() bool { return a.status.Get().DNS.Suffix != "" }, func() {
					uiIconButton(
						iconCopy,
						a.trFn("复制"),
						a.trFn("复制 DNS 后缀"),
						styleNativeInlineIconBtn,
						13,
						nil,
						func() { a.copyDNSSuffix() },
					)
				})
			})
			uiNativeKVRow(a.trFn("特权服务"), func() string { return formatPrivilegedStatus(a.diagnostics.Get(), a.tr) }, false, func() {
				ui.Show(func() bool {
					return runtime.GOOS == "windows" && a.statusLoaded.Get() && a.daemonReachable.Get() && privilegedServiceNeedsRepair(a.diagnostics.Get())
				}, func() {
					ui.Button(a.trFn("修复服务")).
						Style(styleNativeInlineBtn).
						OnClick(func() { a.repairPrivilegedService(c) })
				})
			})
			uiNativeKVRow(a.trFn("直连检测"), func() string { return formatDirectSummary(a.diagnostics.Get().Direct, a.tr) }, false)
			uiNativeKVRow(func() string { return "NAS IP" }, func() string {
				if v := a.diagnostics.Get().NASAddress; v != "" {
					return v
				}
				return "—"
			}, true, func() {
				ui.Show(func() bool {
					return isConnectedState(a.status.Get().State) && a.diagnostics.Get().NASAddress != ""
				}, func() {
					uiIconButton(
						iconExternalLink,
						a.trFn("打开 NAS"),
						a.trFn("在浏览器中打开 NAS 管理页面"),
						styleNativeInlineIconBtn,
						13,
						nil,
						func() { a.openNASInBrowser() },
					)
				})
			})
		})

		// Primary Action Strip (Primary slightly wider than secondary buttons + Re-login + Re-check + neutral Settings in one compact row)
		ui.Row().Style(s.Width(s.Fill), s.Shrink(0), s.Align(s.Center), s.Gap(8)).Children(func() {
			uiLabeledIconButton(
				func() *ui.SVG {
					st := a.status.Get()
					switch {
					case needsLoginState(st.State):
						return iconPersonKey
					case isConnectedState(st.State):
						return iconStop
					default:
						return iconBolt
					}
				},
				func() string { return a.primaryActionLabel(a.status.Get()) },
				func() string { return a.primaryActionLabel(a.status.Get()) },
				false,
				func() bool { return a.busy.Get() || !a.daemonReachable.Get() },
				func() { a.primaryAction(c) },
				styleNativeActionBtn,
				s.MinWidth(108),
			)

			ui.Show(func() bool { return !needsLoginState(a.status.Get().State) }, func() {
				uiLabeledIconButton(
					iconPersonKey,
					a.trFn("重新登录"),
					a.trFn("重新登录"),
					false,
					func() bool { return a.busy.Get() },
					func() { a.openLogin(c, false) },
					styleNativeActionBtn,
				)
			})

			uiLabeledIconButton(
				iconRefresh,
				a.trFn("重新检测"),
				a.trFn("重新检测"),
				false,
				func() bool { return a.busy.Get() || !a.daemonReachable.Get() },
				func() { a.runCommand(c, client.MethodRetry) },
				styleNativeActionBtn,
			)

			uiLabeledIconButton(
				iconGear,
				a.trFn("设置"),
				a.trFn("设置"),
				false,
				nil,
				func() { a.openSettingsWindow() },
				styleNativeActionBtn,
			)
		})

		// Recessed Diagnostics Section: single disclosure toggle (Summary <-> full JSON) + selectable scrollable text
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Shrink(0), s.Align(s.Center)).Children(func() {
				uiLabeledIconButton(
					func() *ui.SVG {
						if a.diagnosticsExpanded.Get() {
							return iconChevronDown
						}
						return iconChevronRight
					},
					a.trFn("诊断详情"),
					a.trFn("详细信息"),
					false,
					nil,
					func() { a.diagnosticsExpanded.Set(!a.diagnosticsExpanded.Peek()) },
					styleNativeDiagToggle,
				)
			})

			ui.Show(func() bool { return !a.diagnosticsExpanded.Get() }, func() {
				ui.ScrollView().Style(
					styleNativeDiagBox,
					s.Height(84),
					s.Shrink(0),
				).Children(func() {
					ui.Show(func() bool {
						return diagnosticsHasError(effectiveDiagnostics(a.diagnostics.Get(), a.status.Get()), a.daemonError.Get())
					}, func() {
						ui.Text(func() string {
							diag := effectiveDiagnostics(a.diagnostics.Get(), a.status.Get())
							return formatDiagnosticsSummary(diag, a.daemonError.Get(), a.tr)
						}).Selectable().Style(styleNativeDiagErrorText, s.Width(s.Fill))
					})
					ui.Show(func() bool {
						return !diagnosticsHasError(effectiveDiagnostics(a.diagnostics.Get(), a.status.Get()), a.daemonError.Get())
					}, func() {
						ui.Text(func() string {
							diag := effectiveDiagnostics(a.diagnostics.Get(), a.status.Get())
							return formatDiagnosticsSummary(diag, a.daemonError.Get(), a.tr)
						}).Selectable().Style(styleNativeDiagText, s.Width(s.Fill))
					})
				})
			})
			ui.Show(func() bool { return a.diagnosticsExpanded.Get() }, func() {
				ui.ScrollView().Style(
					styleNativeDiagBox,
					s.Grow(1),
					s.MinHeight(84),
				).Children(func() {
					ui.Text(func() string {
						diag := effectiveDiagnostics(a.diagnostics.Get(), a.status.Get())
						return formatDiagnosticsJSON(diag, a.daemonError.Get())
					}).Selectable().Style(styleNativeDiagText, s.Width(s.Fill))
				})
			})
		})
	})
}
