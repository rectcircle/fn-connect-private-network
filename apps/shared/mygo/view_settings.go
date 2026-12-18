package main

import (
	"fmt"
	"slices"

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
			ui.SidebarItem("general", nil, a.trPeek("通用"))
			ui.SidebarItem("network", nil, a.trPeek("网络链路"))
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
				ui.Switch(sc.autoStart, "").OnChange(func() {
					sc.toggleAutoStart(sc.autoStart.Peek())
				})
			})
		})

		// About card
		uiCard(func() {
			uiSectionHeader(a.trFn("关于 FnCPN"))
			uiKVRow(a.trFn("版本"), func() string { return version.Current }, true)
			uiKVRow(func() string { return "Commit" }, func() string {
				if version.Revision != "" {
					return version.Revision
				}
				return "dev"
			}, true, func() {
				ui.Button(a.trFn("复制")).Style(styleCompactBtn).OnClick(func() {
					a.copyCommitInfo()
				})
			})
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
				ui.Button(a.trFn("官网")).Style(styleCompactBtn).OnClick(func() { a.openWebsiteURL() })
				ui.Button(a.trFn("开源仓库")).Style(styleCompactBtn).OnClick(func() { a.openRepoURL() })
				ui.Button(a.trFn("捐赠支持")).Style(styleCompactBtn).OnClick(func() { a.openDonateURL() })
			})
		})
	})
}

func (a *app) settingsNetworkTab(c *ui.Context) {
	sc := a.settings
	ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
		// 1. Link Priority Card (D2: switch + move up / move down + restore defaults)
		uiCard(func() {
			uiSectionHeader(a.trFn("链路优先级"), func() {
				ui.Button(a.trFn("恢复默认")).
					Style(styleCompactBtn).
					Disabled(func() bool { return sc.linkBusy.Get() }).
					OnClick(func() { sc.resetLinks(c) })
			})
			ui.Text(a.trFn("按顺序尝试建立连接，可禁用或调整链路优先级")).Style(styleCaption)

			ui.Show(func() bool { return sc.linkError.Get() != "" }, func() {
				ui.Text(sc.linkError).Style(styleDangerTxt)
			})

			ui.For(sc.links, func(item client.LinkPreference) string { return item.Link }, func(item client.LinkPreference) {
				linkKey := item.Link
				enabledSig := ui.NewSignal(item.Enabled)
				lastEnabled := item.Enabled
				ui.Effect(func() {
					cur := enabledSig.Get()
					if cur != lastEnabled {
						lastEnabled = cur
						v := cur
						c.Post(func() { sc.setLinkEnabled(c, linkKey, v) })
					}
				})
				findIdx := func() int {
					for i, l := range sc.links.Get() {
						if l.Link == linkKey {
							return i
						}
					}
					return -1
				}
				ui.Row().Style(styleKVRow).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
						ui.Switch(enabledSig, "")
						ui.Text(func() string { return speedTestLinkLabel(linkKey, a.tr) }).Style(styleBody)
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(spaceXS)).Children(func() {
						ui.Button(a.trFn("上移")).
							Style(styleCompactBtn).
							Disabled(func() bool { return sc.linkBusy.Get() || findIdx() <= 0 }).
							OnClick(func() { sc.moveLink(c, findIdx(), -1) })
						ui.Button(a.trFn("下移")).
							Style(styleCompactBtn).
							Disabled(func() bool { i := findIdx(); return sc.linkBusy.Get() || i < 0 || i >= len(sc.links.Get())-1 }).
							OnClick(func() { sc.moveLink(c, findIdx(), 1) })
					})
				})
			})
		})

		// 2. Cloudflare Entry & Smart Selection Card
		uiCard(func() {
			uiSectionHeader(a.trFn("Cloudflare 入口与优选"))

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
				})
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
						ui.Select(sc.cfAddrFamily, []string{"ipv4", "ipv6"})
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
								ui.Checkbox(chk, speedTestLinkLabel(k, a.trPeek))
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
