package main

import (
	"fmt"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

func (a *app) settingsView() {
	c := ui.Current()
	sc := a.settings
	sc.setUIContext(c)
	sc.loadAll(c)
	ui.OnCleanup(sc.cancelStreams)

	// Sync entry mode selector changes to daemon.
	lastMode := sc.entryMode.Peek()
	ui.Effect(func() {
		cur := sc.entryMode.Get()
		if cur != lastMode {
			lastMode = cur
			v := cur
			c.Post(func() { sc.selectEntryMode(c, v) })
		}
	})

	// Sync manual address family selector changes to address editor preview.
	lastFamily := sc.cfAddrFamily.Peek()
	ui.Effect(func() {
		cur := sc.cfAddrFamily.Get()
		if cur != lastFamily {
			lastFamily = cur
			c.Post(func() { sc.refreshAddressEditor(c) })
		}
	})

	ui.Row().Style(styleWindowShell).Children(func() {
		// Left Sidebar Navigation
		ui.Sidebar(sc.activeTab, func() {
			ui.SidebarItem("general", iconGear, a.trPeek("通用")).Style(styleClickable)
			ui.SidebarItem("network", iconNetwork, a.trPeek("网络链路")).Style(styleClickable)
		}).Style(styleSidebar)

		// Right Scrollable Content
		ui.ScrollView().Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(styleSettingsContent).Children(func() {
				ui.Show(func() bool { return sc.settingsErr.Get() != "" }, func() {
					uiBanner(toneDanger, sc.settingsErr)
				})

				ui.Show(func() bool { return sc.activeTab.Get() == "general" }, func() {
					a.settingsGeneralTab(c)
				})
				ui.Show(func() bool { return sc.activeTab.Get() == "network" }, func() {
					a.settingsNetworkTab(c)
				})
			})
		})

		// Shared Confirmation Dialog (Cloudflare entry / Measurement preview)
		ui.AlertDialog(
			sc.confirmOpen,
			sc.confirmTitle,
			sc.confirmMessage,
			ui.AlertButton{
				Label:   a.trPeek("取消"),
				OnClick: func() { sc.dismissConfirm() },
			},
			ui.AlertButton{
				Label:   a.trPeek("确认"),
				OnClick: func() { sc.runConfirm() },
			},
		)
	})
}

func (a *app) settingsGeneralTab(c *ui.Context) {
	sc := a.settings
	ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
		// Startup card
		uiCard(func() {
			uiSectionHeader(a.trFn("启动设置"))
			ui.Row().Style(styleKVRow).Children(func() {
				ui.Column().Style(s.Gap(spaceXS)).Children(func() {
					ui.Text(a.trFn("开机自动启动")).Style(styleBody)
					ui.Text(a.trFn("登录系统后自动在后台启动 FnCPN")).Style(styleCaption)
				})
				ui.Switch(sc.autoStart, "").Style(styleClickable).OnChange(func() {
					sc.toggleAutoStart(sc.autoStart.Peek())
				})
			})
		})

		// About card (48×48 AppIcon + FnCPN + icon-only copy commit + external links)
		uiCard(func() {
			uiSectionHeader(a.trFn("关于 FnCPN"))
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14)).Children(func() {
				if bmp := embeddedAppIconBitmap(); bmp != nil {
					ui.Image(bmp).Style(s.Width(48), s.Height(48), s.Radius(11))
				}
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text("FnCPN").Style(styleDisplay)
					ui.Text("v" + version.Current).Style(styleCaption)
				})
			})
			uiKVRow(a.trFn("版本"), func() string { return version.Current }, true)
			uiKVRow(func() string { return "Commit" }, func() string {
				if version.Revision != "" {
					return version.Revision
				}
				return "dev"
			}, true, func() {
				uiIconButton(
					iconCopy,
					a.trFn("复制"),
					a.trFn("复制"),
					styleNativeInlineIconBtn,
					13,
					nil,
					func() { a.copyCommitInfo() },
				)
			})
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
				uiLabeledIconButton(iconExternalLink, a.trFn("官网"), a.trFn("官网"), false, nil, func() { a.openWebsiteURL() }, styleCompactBtn)
				uiLabeledIconButton(iconExternalLink, a.trFn("开源仓库"), a.trFn("开源仓库"), false, nil, func() { a.openRepoURL() }, styleCompactBtn)
				uiLabeledIconButton(iconExternalLink, a.trFn("捐赠支持"), a.trFn("捐赠支持"), false, nil, func() { a.openDonateURL() }, styleCompactBtn)
			})
		})
	})
}

func (a *app) settingsNetworkTab(c *ui.Context) {
	sc := a.settings
	ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
		// 1. Enabled Links and Priority Card (locked LAN row + drag-to-reorder remote links + switches + move up/down + restore defaults)
		uiCard(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(spaceSM)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(spaceXS)).Children(func() {
					ui.Text(a.trFn("开关与优先级")).Style(styleSection)
					uiHelpIconButton(
						func() string { return a.tr("开关与优先级") },
						a.trFn("打开或关闭开关可启用或禁用对应链路；拖动远程链路可调整优先级。连接时按从上到下的顺序尝试已启用的链路。局域网始终优先，且不可关闭或调整顺序。"),
					)
				})
				ui.Button(a.trFn("恢复默认")).
					Style(styleCompactBtn).
					Disabled(func() bool { return sc.linkBusy.Get() }).
					OnClick(func() { sc.resetLinks(c) })
			})
			ui.Text(a.trFn("按顺序尝试建立连接，可禁用或调整链路优先级")).Style(styleCaption)

			ui.Show(func() bool { return sc.linkError.Get() != "" }, func() {
				ui.Text(sc.linkError).Style(styleDangerTxt)
			})

			// Row 0: Local network is always first, enabled, and cannot be dragged or disabled.
			localAlwaysOn := ui.NewSignal(true)
			ui.Row().Style(styleLinkRowLocked).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
					ui.Icon(iconGrip).Style(s.FontSize(13), s.TextColor(colorNativeSubtle))
					ui.Text(func() string {
						return a.tr("局域网") + a.tr(" · 始终优先")
					}).Style(styleCaption)
				})
				ui.Switch(localAlwaysOn, "").Disabled(true)
			})

			// Rows 1..N: Remote links support drag-and-drop priority reordering, switch toggling, and move up/down buttons.
			ui.List(sc.links, func(item client.LinkPreference) string { return item.Link }, func(item client.LinkPreference, r ui.ListRow) {
				linkKey := item.Link
				enabledSig := sc.linkEnabledSig(linkKey, item.Enabled)
				ui.Row().Style(s.Width(s.Fill), s.Height(42), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(spaceSM)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
						ui.Icon(iconGrip).Style(s.FontSize(13), s.TextColor(colorNativeMuted))
						ui.Text(func() string {
							label := speedTestLinkLabel(linkKey, a.tr)
							if a.status.Get().Path == linkKey {
								return label + a.tr(" · 当前使用")
							}
							if !enabledSig.Get() {
								return label + a.tr(" · 已禁用")
							}
							return label
						}).Style(styleBody, s.TextColor(func() s.Color {
							if !enabledSig.Get() {
								return colorNativeMuted
							}
							return colorNativeText
						}))
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(spaceXS)).Children(func() {
						ui.Button(a.trFn("上移")).
							Style(styleCompactBtn).
							Disabled(func() bool { return sc.linkBusy.Get() || r.Index() <= 0 }).
							OnClick(func() { sc.moveLink(c, r.Index(), -1) })
						ui.Button(a.trFn("下移")).
							Style(styleCompactBtn).
							Disabled(func() bool { i := r.Index(); return sc.linkBusy.Get() || i < 0 || i >= len(sc.links.Get())-1 }).
							OnClick(func() { sc.moveLink(c, r.Index(), 1) })
						ui.Switch(enabledSig, "").
							Style(styleClickable).
							Disabled(func() bool { return sc.linkBusy.Get() }).
							OnChange(func() {
								sc.setLinkEnabled(c, linkKey, enabledSig.Peek())
							})
					})
				})
			}).
				RowHeight(42).
				MoveAnimation(ui.Animation{Duration: 180 * time.Millisecond}).
				RowStyle(styleLinkRowDraggable).
				Reorder(func(rows []int, to int) {
					sc.reorderLinks(c, rows, to)
				}).
				Label(a.trFn("链路优先级")).
				Style(s.Width(s.Fill), s.Height(func() float32 {
					n := len(sc.links.Get())
					if n < 1 {
						n = 1
					}
					return float32(n * 42)
				}))
		})

		// 2. Cloudflare Entry & Smart Selection Card
		uiCard(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(spaceXS)).Children(func() {
				ui.Text(a.trFn("Cloudflare 入口与优选")).Style(styleSection)
				uiHelpIconButton(
					func() string { return a.tr("Cloudflare 入口与优选") },
					a.trFn("选择本设备连接当前 NAS 时使用的 Cloudflare 入口 IP。可由客户端自动选择，也可手动指定。仅在使用 Cloudflare 隧道时生效。"),
				)
			})

			ui.Show(func() bool { return sc.cfError.Get() != "" }, func() {
				ui.Text(sc.cfError).Style(styleDangerTxt)
			})

			uiKVRow(a.trFn("当前入口"), func() string {
				st := sc.cfStatus.Get()
				if st.CurrentIP != "" {
					return st.CurrentIP
				}
				if st.ActualIP != "" {
					return st.ActualIP
				}
				return "—"
			}, true)
			uiKVRow(a.trFn("最近优选"), func() string {
				return formatEntryTime(sc.cfStatus.Get().TestedAt)
			}, true)

			uiFormField(a.trFn("入口策略"), func() {
				ui.SelectNamed(sc.entryMode, entrySelectionModes, func(mode string) string {
					return entryModeLabel(mode, a.trPeek)
				}).Style(styleClickable)
			})

			// Optimize actions
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
				ui.PrimaryButton(a.trFn("智能优选")).
					Style(stylePrimaryBtn).
					Disabled(func() bool { return sc.cfBusy.Get() || sc.cfOptimizing.Get() }).
					OnClick(func() { sc.startOptimizeCloudflare(c, true) })
				ui.Button(a.trFn("手动优选")).
					Style(styleSecondaryBtn).
					Disabled(func() bool { return sc.cfBusy.Get() || sc.cfOptimizing.Get() }).
					OnClick(func() { sc.startOptimizeCloudflare(c, false) })
				ui.Show(func() bool { return sc.cfOptimizing.Get() }, func() {
					ui.Button(a.trFn("取消优选")).
						Style(styleSecondaryBtn).
						OnClick(func() { sc.cancelOptimizeCloudflare() })
				})
			})

			// Live optimization progress
			ui.Show(func() bool { return sc.cfOptimizing.Get() || sc.cfStatus.Get().Message != "" }, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
					ui.Show(func() bool { return sc.cfOptimizing.Get() }, func() {
						ui.Spinner()
					})
					ui.Text(func() string {
						st := sc.cfStatus.Get()
						if st.Message != "" {
							return st.Message
						}
						if st.Total > 0 {
							return fmt.Sprintf("%s (%d/%d · %.1f Mbps)", st.Stage, st.Candidate, st.Total, st.Mbps)
						}
						return st.Stage
					}).Style(styleCaption)
				})
			})

			// Manual address editor
			ui.Show(func() bool { return sc.entryMode.Get() == "manual" }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(spaceSM)).Children(func() {
					uiFormField(a.trFn("地址族"), func() {
						ui.Select(sc.cfAddrFamily, []string{"ipv4", "ipv6"}).Style(styleClickable)
					})
					ui.Row().Style(s.Width(s.Fill), s.Gap(spaceSM)).Children(func() {
						ui.Column().Style(s.Grow(1), s.Gap(spaceXS)).Children(func() {
							ui.Text(a.trFn("网段前缀")).Style(styleCaption)
							ui.TextInput(sc.cfAddrPrefix).
								Placeholder("104.16.0.0/16").
								Style(styleInput)
						})
						ui.Column().Style(s.Grow(1), s.Gap(spaceXS)).Children(func() {
							ui.Text(a.trFn("入口后缀 / IP")).Style(styleCaption)
							ui.TextInput(sc.cfAddrSuffix).
								Placeholder("104.16.132.229").
								Style(styleInput)
						})
					})
					ui.Row().Style(s.Gap(spaceSM)).Children(func() {
						ui.Button(a.trFn("校验地址")).
							Style(styleSecondaryBtn).
							OnClick(func() { sc.refreshAddressEditor(c) })
						ui.PrimaryButton(a.trFn("应用入口")).
							Style(stylePrimaryBtn).
							Disabled(func() bool { return sc.cfBusy.Get() }).
							OnClick(func() { sc.submitManualCloudflareEntry(c) })
					})
				})
			})

			// Candidates / History collapsible
			ui.Collapsible(a.trPeek("候选入口列表"), sc.cfHistoryOpen, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS)).Children(func() {
					ui.Show(func() bool { return len(sc.cfStatus.Get().Candidates) == 0 }, func() {
						ui.Text(a.trFn("暂无候选入口，请先运行优选")).Style(styleCaption)
					})
					ui.For(func() []string { return sc.cfStatus.Get().Candidates }, func(ip string) string { return ip }, func(ip string) {
						candidateIP := ip
						ui.Row().Style(styleKVRow).Children(func() {
							ui.Text(candidateIP).Style(styleMono)
							ui.Button(a.trFn("应用")).
								Style(styleCompactBtn).
								Disabled(func() bool { return sc.cfBusy.Get() }).
								OnClick(func() { sc.applyCandidateIP(c, candidateIP, sc.cfStatus.Peek().TestedAt) })
						})
					})
				})
			})
		})

		// 3. Link Speedtest Card
		uiCard(func() {
			uiSectionHeader(a.trFn("链路测速"))

			ui.Show(func() bool { return sc.speedError.Get() != "" }, func() {
				ui.Text(sc.speedError).Style(styleDangerTxt)
			})

			// Target selector popover + Start / Cancel buttons
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
				ui.Popover(
					ui.Button(func() string { return speedTestTargetSummary(sc.speedTargets.Get(), a.tr) }).
						Style(styleSecondaryBtn).
						OnClick(func() { sc.speedPopoverOpen.Set(!sc.speedPopoverOpen.Peek()) }),
					sc.speedPopoverOpen,
					func(panel ui.Element) {
						ui.Column().Style(s.Padding(spaceMD), s.Gap(spaceXS)).Children(func() {
							for _, linkKey := range allSpeedTestLinks {
								k := linkKey
								initChecked := slices.Contains(sc.speedTargets.Peek(), k)
								chk := ui.NewSignal(initChecked)
								lastChk := initChecked
								ui.Effect(func() {
									cur := chk.Get()
									if cur != lastChk {
										lastChk = cur
										c.Post(func() { sc.toggleSpeedTarget(k) })
									}
								})
								ui.Checkbox(chk, speedTestLinkLabel(k, a.trPeek)).Style(styleClickable)
							}
						})
					},
				)

				ui.PrimaryButton(a.trFn("开始测速")).
					Style(stylePrimaryBtn).
					Disabled(func() bool { return sc.speedRunning.Get() }).
					OnClick(func() { sc.startSpeedTest(c) })

				ui.Show(func() bool { return sc.speedRunning.Get() }, func() {
					ui.Button(a.trFn("取消测速")).
						Style(styleSecondaryBtn).
						OnClick(func() { sc.cancelSpeedTest() })
				})
			})

			// Live progress & Canvas
			ui.Show(func() bool { return sc.speedRunning.Get() || sc.speedStatus.Get().Stage != "" }, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
					ui.Show(func() bool { return sc.speedRunning.Get() }, func() {
						ui.Spinner()
					})
					ui.Text(func() string {
						st := sc.speedStatus.Get()
						stageLabel := speedTestStageLabel(st.Stage, a.tr)
						metric := speedTestStageMetric(st)
						linkLabel := speedTestLinkLabel(st.Link, a.tr)
						switch {
						case linkLabel != "" && metric != "":
							return fmt.Sprintf("%s · %s · %s", linkLabel, stageLabel, metric)
						case linkLabel != "":
							return fmt.Sprintf("%s · %s", linkLabel, stageLabel)
						case metric != "":
							return fmt.Sprintf("%s · %s", stageLabel, metric)
						default:
							return stageLabel
						}
					}).Style(styleCaption)
				})
			})

			canvasBox := ui.Box().
				Style(s.Width(s.Fill), s.Height(184), s.Radius(12)).
				Draw(func(p *ui.Painter, r ui.Rect) {
					paintSpeedTestCanvas(p, r, sc.speedAnimSnapshot(), a.trPeek)
				})
			ui.Effect(func() {
				_ = sc.speedStatus.Get()
				_ = a.lang.Get()
				canvasBox.Repaint()
			})

			// 4-column Results Table
			ui.Show(func() bool { return len(sc.speedStatus.Get().Results) > 0 }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS)).Children(func() {
					ui.Row().Style(styleKVRow).Children(func() {
						ui.Text(a.trFn("链路")).Style(styleCaption)
						ui.Text(a.trFn("延迟")).Style(styleCaption)
						ui.Text(a.trFn("下载")).Style(styleCaption)
						ui.Text(a.trFn("上传")).Style(styleCaption)
					})
					ui.For(func() []client.SpeedTestResult { return sc.speedStatus.Get().Results }, func(r client.SpeedTestResult) string { return r.Link }, func(r client.SpeedTestResult) {
						res := r
						ui.Row().Style(styleKVRow).Children(func() {
							ui.Text(func() string { return speedTestLinkLabel(res.Link, a.tr) }).Style(styleBody)
							ui.Text(formatLatencyMS(res.LatencyMS)).Style(styleMono)
							ui.Text(formatMbps(res.DownloadMbps)).Style(styleMono)
							ui.Text(formatMbps(res.UploadMbps)).Style(styleMono)
						})
					})
				})
			})

			// Collapsible error / raw details
			ui.Collapsible(a.trPeek("测速详情"), sc.speedDetailsOpen, func() {
				ui.Column().Style(styleMonoBox).Children(func() {
					ui.Text(func() string {
						st := sc.speedStatus.Get()
						if st.Error != "" {
							return st.Error
						}
						if st.RestoreError != "" {
							return st.RestoreError
						}
						return a.tr("无异常")
					}).Style(styleMonoMuted)
				})
			})
		})
	})
}
