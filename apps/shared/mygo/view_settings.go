package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

func (a *app) settingsView() {
	c := ui.Current()
	sc := a.settings
	sc.setUIContext(c)
	sc.loadAll(c)
	ui.OnCleanup(sc.cancelStreams)

	// Sync entry mode selector changes to daemon (ignoring programmatic snapshot renders).
	lastMode := sc.entryMode.Peek()
	ui.Effect(func() {
		cur := sc.entryMode.Get()
		if cur != lastMode {
			lastMode = cur
			if sc.cfRendering {
				return
			}
			v := cur
			c.Post(func() { sc.selectEntryMode(c, v) })
		}
	})

	// Sync manual address family selector changes to address editor preview (reset prefix & suffix).
	lastFamily := sc.cfAddrFamily.Peek()
	ui.Effect(func() {
		cur := sc.cfAddrFamily.Get()
		if cur != lastFamily {
			lastFamily = cur
			if sc.cfRendering {
				return
			}
			c.Post(func() { sc.editAddress(c, true, false) })
		}
	})

	// Sync manual address prefix selector changes to address editor preview (clear suffix).
	lastPrefix := sc.cfAddrPrefix.Peek()
	ui.Effect(func() {
		cur := sc.cfAddrPrefix.Get()
		if cur != lastPrefix {
			lastPrefix = cur
			if sc.cfRendering {
				return
			}
			c.Post(func() { sc.editAddress(c, false, true) })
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

		// Interactive Cloudflare Entry Recommendation Review Dialog (aligned with legacy showEntryRecommendation)
		ui.Dialog(sc.cfReviewOpen, func(panel ui.Element) {
			ui.Column().Style(s.Width(480), s.Padding(spaceLG), s.Gap(spaceMD)).Children(func() {
				ui.Text(a.trFn("选择 Cloudflare 入口")).Style(styleSection)
				ui.Text(func() string {
					rep := sc.cfReport.Get()
					sel := sc.cfSelectedCandidate.Get()
					if rep.ApplyBlocked || sel == "" || !isCandidateEligible(rep.View.Rows, sel) {
						if rep.Message != "" {
							return a.tr(rep.Message)
						}
						return a.tr("没有入口完成下载和上传，未修改配置。请查看各项失败原因。")
					}
					return a.tr("测速结果反映这台设备到 Cloudflare 入口的速度，按下载 80%、上传 20% 评分。你也可以选择其他入口。")
				}).Style(styleCaption)

				ui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(120), s.MaxHeight(260)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS)).Children(func() {
						ui.For(func() []cf.MeasurementRow { return sc.cfReport.Get().View.Rows }, func(r cf.MeasurementRow) string { return r.ID }, func(r cf.MeasurementRow) {
							row := r
							ui.Row().
								Style(
									s.Width(s.Fill),
									s.Padding(8, 10),
									s.Radius(radiusInput),
									s.Align(s.Center),
									s.Justify(s.SpaceBetween),
									s.Gap(spaceSM),
									s.BorderWidth(1),
									s.BorderColor(colorNativeDivider),
									s.When(func() bool { return sc.cfSelectedCandidate.Get() == row.IP && row.Eligible }, styleLinkRowSelected),
									s.When(func() bool { return row.Eligible }, styleClickable),
								).
								OnClick(func() {
									if row.Eligible {
										sc.cfSelectedCandidate.Set(row.IP)
									}
								}).
								Children(func() {
									ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
										ui.Text(func() string {
											title := row.IP
											if row.Recommended {
												title += " · " + a.tr("推荐")
											}
											if row.Current {
												title += " · " + a.tr("当前")
											}
											return title
										}).Style(styleMono, s.TextColor(func() s.Color {
											if !row.Eligible {
												return colorNativeMuted
											}
											return colorNativeText
										}))
										ui.Text(func() string {
											return formatEntryMetricRow(row, a.tr)
										}).Style(styleCaption)
									})
								})
						})
					})
				})

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(spaceSM)).Children(func() {
					ui.Button(a.trFn("保留当前配置")).
						Style(styleSecondaryBtn).
						OnClick(func() { sc.dismissReview(c) })
					ui.PrimaryButton(a.trFn("应用所选入口")).
						Style(stylePrimaryBtn).
						Disabled(func() bool {
							rep := sc.cfReport.Get()
							return sc.cfBusy.Get() || rep.ApplyBlocked || !isCandidateEligible(rep.View.Rows, sc.cfSelectedCandidate.Get())
						}).
						OnClick(func() { sc.applySelectedReviewCandidate(c) })
				})
			})
		})

		// Cloudflare Entry Failure Dialog (aligned with legacy showEntryFailure)
		ui.AlertDialog(
			sc.cfFailureOpen,
			sc.cfFailureTitle,
			func() string {
				sum := sc.cfFailureSummary.Get()
				det := sc.cfFailureDetail.Get()
				if det != "" && det != sum {
					return sum + "\n\n" + det
				}
				return sum
			},
			ui.AlertButton{
				Label:   a.trPeek("知道了"),
				OnClick: func() { sc.dismissEntryFailure(c) },
			},
		)

		// Cloudflare Entry Notice Dialog (no-change notification)
		ui.AlertDialog(
			sc.cfNoticeOpen,
			sc.cfNoticeTitle,
			func() string { return "" },
			ui.AlertButton{
				Label:   a.trPeek("知道了"),
				OnClick: func() { sc.dismissEntryNotice(c) },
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
	localAlwaysOn := ui.NewSignal(true)
	pendingSelect := ui.NewSignal("pending")
	pendingEmpty := ui.NewSignal("")
	ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
		// Top NAS & current link summary (aligned with legacy macOS buildLinks summary)
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(a.trFn("网络链路")).Style(styleSection)
			ui.Text(func() string {
				fnID := sc.linkFNID.Get()
				if fnID == "" {
					fnID = a.diagnostics.Get().FNID
				}
				if fnID == "" {
					return a.tr("请先登录 NAS")
				}
				return strings.ReplaceAll(a.tr("当前 NAS：{0}"), "{0}", fnID)
			}).Style(styleBody)
			ui.Text(func() string {
				return strings.ReplaceAll(a.tr("当前链路：{0}"), "{0}", a.pathLabel(a.status.Get().Path))
			}).Style(styleCaption)
		})

		// 1. Enabled Links and Priority Card (locked LAN row + selectable drag-to-reorder remote links + switches + bottom selection action bar)
		uiCard(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(spaceXS)).Children(func() {
				ui.Text(a.trFn("开关与优先级")).Style(styleSection)
				uiHelpIconButton(
					func() string { return a.tr("开关与优先级") },
					a.trFn("打开或关闭开关可启用或禁用对应链路；拖动远程链路可调整优先级。连接时按从上到下的顺序尝试已启用的链路。局域网始终优先，且不可关闭或调整顺序。"),
				)
			})

			ui.Show(func() bool { return sc.linkError.Get() != "" }, func() {
				ui.Text(sc.linkError).Style(styleDangerTxt)
			})

			// Unified rows container (2px inter-row spacing matching legacy NSTableView intercellSpacing)
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				// Row 0: Local network is always first, enabled, and cannot be dragged or disabled.
				ui.Row().Style(styleLinkRowLocked).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
						ui.Icon(iconGrip).Style(s.FontSize(13), s.TextColor(colorNativeSubtle))
						ui.Text(func() string {
							return a.tr("局域网") + a.tr(" · 始终优先")
						}).Style(styleCaption)
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
						ui.Text(a.trFn("不可修改")).Style(s.FontSize(11), s.TextColor(colorNativeSubtle))
						ui.Switch(localAlwaysOn, "").Disabled(true)
					})
				})

				// Rows 1..N: Remote links support click-to-select, drag-and-drop priority reordering, and switch toggling.
				ui.List(sc.links, func(item client.LinkPreference) string { return item.Link }, func(item client.LinkPreference, r ui.ListRow) {
					linkKey := item.Link
					enabledSig := sc.linkEnabledSig(linkKey, item.Enabled)
					ui.Row().
						Style(
							s.Width(s.Fill),
							s.Height(42),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(spaceSM),
							s.Padding(0, 8),
							s.Radius(radiusInput),
							s.When(func() bool { return sc.selectedLink.Get() == linkKey }, styleLinkRowSelected),
						).
						OnClick(func() { sc.selectLink(linkKey) }).
						Children(func() {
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
							ui.Switch(enabledSig, "").
								Style(styleClickable).
								Disabled(func() bool { return sc.linkBusy.Get() }).
								OnChange(func() {
									sc.setLinkEnabled(c, linkKey, enabledSig.Peek())
								})
						})
				}).
					RowHeight(44).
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
						return float32(n * 44)
					}))
			})

			// Selection-based priority action bar (aligned with legacy macOS bottom Up/Down/Restore controls)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
				ui.Button(a.trFn("上移")).
					Style(styleNativeActionBtn).
					Disabled(func() bool { return sc.linkBusy.Get() || sc.selectedLinkIndex(sc.links.Get()) <= 0 }).
					OnClick(func() { sc.moveSelectedLink(c, -1) })
				ui.Button(a.trFn("下移")).
					Style(styleNativeActionBtn).
					Disabled(func() bool {
						links := sc.links.Get()
						i := sc.selectedLinkIndex(links)
						return sc.linkBusy.Get() || i < 0 || i >= len(links)-1
					}).
					OnClick(func() { sc.moveSelectedLink(c, 1) })
				ui.Button(a.trFn("恢复默认设置")).
					Style(styleNativeActionBtn).
					Disabled(func() bool { return sc.linkBusy.Get() }).
					OnClick(func() { sc.resetLinks(c) })
			})
		})

		// 2. Cloudflare Entry Configuration Card (aligned with legacy macOS buildLinks cfGroup)
		uiCard(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(spaceXS)).Children(func() {
				ui.Text(a.trFn("Cloudflare 入口配置")).Style(styleSection)
				uiHelpIconButton(
					func() string { return a.tr("Cloudflare 入口配置") },
					a.trFn("选择本设备连接当前 NAS 时使用的 Cloudflare 入口 IP。可由客户端自动选择，也可手动指定。仅在使用 Cloudflare 隧道时生效。"),
				)
			})

			ui.Show(func() bool { return sc.cfError.Get() != "" }, func() {
				ui.Text(sc.cfError).Style(styleDangerTxt)
			})

			isEditable := func() bool {
				return sc.cfSnapshot.Get().Controls.Editable || sc.entryMode.Get() == "manual"
			}
			isAddrDisabled := func() bool {
				return !isEditable() || sc.cfBusy.Get() || sc.cfOptimizing.Get()
			}

			// Always-visible IP Version / Prefix / Entry IP rows (read-only in DNS & smart modes, editable in manual mode)
			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				// Row 1: IP Version
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Text(a.trFn("IP 版本")).Style(styleFormRowLabel)
					ui.Show(func() bool { return sc.cfAddrEditor.Get().Pending }, func() {
						ui.Show(func() bool { return sc.cfAddrEditor.Get().Placeholder == "当前网络待选择" }, func() {
							ui.SelectNamed(pendingSelect, []string{"pending"}, func(string) string {
								return a.trPeek("当前网络待选择")
							}).Disabled(true).Style(s.Width(260))
						}, func() {
							ui.SelectNamed(pendingSelect, []string{"pending"}, func(string) string {
								p := sc.cfAddrEditor.Peek().Placeholder
								if p == "" {
									p = "待选择"
								}
								return a.trPeek(p)
							}).Disabled(true).Style(s.Width(260))
						})
					}, func() {
						ui.SelectNamed(sc.cfAddrFamily, []string{"4", "6"}, func(fam string) string {
							titles := sc.cfSnapshot.Peek().Controls.FamilyTitles
							if fam == "6" {
								if len(titles) > 1 && titles[1] != "" {
									return a.trPeek(titles[1])
								}
								return "IPv6"
							}
							if len(titles) > 0 && titles[0] != "" {
								return a.trPeek(titles[0])
							}
							return "IPv4"
						}).
							Disabled(isAddrDisabled).
							Style(s.Width(260), styleClickable)
					})
				})

				// Row 2: Prefix / Subnet
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Text(a.trFn("网段")).Style(styleFormRowLabel)
					ui.Show(func() bool { return sc.cfAddrEditor.Get().Pending }, func() {
						ui.Show(func() bool { return sc.cfAddrEditor.Get().Placeholder == "当前网络待选择" }, func() {
							ui.SelectNamed(pendingSelect, []string{"pending"}, func(string) string {
								return a.trPeek("当前网络待选择")
							}).Disabled(true).Style(s.Width(260))
						}, func() {
							ui.SelectNamed(pendingSelect, []string{"pending"}, func(string) string {
								p := sc.cfAddrEditor.Peek().Placeholder
								if p == "" {
									p = "待选择"
								}
								return a.trPeek(p)
							}).Disabled(true).Style(s.Width(260))
						})
					}, func() {
						ui.Show(func() bool { return len(sc.cfAddrEditor.Get().Prefixes) > 0 }, func() {
							ui.Show(func() bool { return sc.cfAddrEditor.Get().Family == "6" }, func() {
								ui.Select(sc.cfAddrPrefix, sc.cfAddrEditor.Peek().Prefixes).
									Disabled(isAddrDisabled).
									Style(s.Width(260), styleClickable)
							}, func() {
								ui.Select(sc.cfAddrPrefix, sc.cfAddrEditor.Peek().Prefixes).
									Disabled(isAddrDisabled).
									Style(s.Width(260), styleClickable)
							})
						}, func() {
							ui.TextInput(sc.cfAddrPrefix).
								Placeholder("104.16.0.0/16").
								Disabled(isAddrDisabled).
								Style(s.Width(260), s.Radius(radiusInput))
						})
					})
				})

				// Row 3: Entry IP
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Text(a.trFn("入口 IP")).Style(styleFormRowLabel)
					ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Gap(spaceXS)).Children(func() {
						ui.Show(func() bool {
							ed := sc.cfAddrEditor.Get()
							return !ed.Pending && (ed.Fixed != "" || ed.Separator != "")
						}, func() {
							ui.Text(func() string {
								ed := sc.cfAddrEditor.Get()
								return ed.Fixed + ed.Separator
							}).Style(styleMono)
						})
						ui.Show(func() bool { return sc.cfAddrEditor.Get().Pending }, func() {
							ui.Show(func() bool { return sc.cfAddrEditor.Get().Placeholder == "当前网络待选择" }, func() {
								ui.TextInput(pendingEmpty).
									Placeholder(a.trPeek("当前网络待选择")).
									Disabled(true).
									Style(s.Width(260), s.Radius(radiusInput))
							}, func() {
								ui.TextInput(pendingEmpty).
									Placeholder(a.trPeek("待选择")).
									Disabled(true).
									Style(s.Width(260), s.Radius(radiusInput))
							})
						}, func() {
							ui.TextInput(sc.cfAddrSuffix).
								Placeholder(a.trPeek("填写地址后缀或粘贴完整 IP")).
								OnSubmit(func() { sc.submitManualCloudflareEntry(c) }).
								Disabled(isAddrDisabled).
								Style(s.Width(260), s.Radius(radiusInput))
						})
						ui.Show(isEditable, func() {
							ui.PrimaryButton(a.trFn("应用入口")).
								Style(stylePrimaryBtn).
								Disabled(func() bool { return sc.cfBusy.Get() || sc.cfOptimizing.Get() }).
								OnClick(func() { sc.submitManualCloudflareEntry(c) })
						})
					})
				})

				// Row 4: Entry selection mode (5 modes + backend titles + mode description)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Text(a.trFn("入口选择")).Style(styleFormRowLabel)
					ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Gap(spaceSM), s.Wrap(true)).Children(func() {
						ui.SelectNamed(sc.entryMode, entrySelectionModes, func(mode string) string {
							return entryModeLabelWithTitles(mode, sc.entryView.Peek().Titles, a.trPeek)
						}).
							Disabled(func() bool {
								ev := sc.entryView.Get()
								return sc.cfBusy.Get() || sc.cfOptimizing.Get() || (len(ev.Titles) > 0 && !ev.Available)
							}).
							Style(s.MinWidth(170), styleClickable)
						ui.Show(func() bool { return sc.entryView.Get().Description != "" }, func() {
							ui.Text(func() string { return a.tr(sc.entryView.Get().Description) }).Style(styleCaption)
						})
					})
				})

				ui.Show(func() bool { return sc.cfAddrError.Get() != "" }, func() {
					ui.Text(sc.cfAddrError).Style(styleDangerTxt)
				})
			})

			// Single backend-driven action button + spinner (aligned with legacy cfOptimize + cfSpinner)
			ui.Show(func() bool {
				snap := sc.cfSnapshot.Get()
				if sc.cfOptimizing.Get() {
					return true
				}
				if snap.Controls.Action != "" || snap.Controls.Selection.Action != "" {
					return true
				}
				// Fallback when daemon/mock omits Controls metadata.
				return len(snap.Controls.Selection.Titles) == 0
			}, func() {
				ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
					ui.PrimaryButton(func() string {
						if sc.cfOptimizing.Get() {
							return a.tr("取消入口测试")
						}
						snap := sc.cfSnapshot.Get()
						if snap.Controls.Action != "" {
							return a.tr(snap.Controls.Action)
						}
						if snap.Controls.Selection.Action != "" {
							return a.tr(snap.Controls.Selection.Action)
						}
						return a.tr("一键配置")
					}).
						Style(stylePrimaryBtn).
						Disabled(func() bool {
							if sc.cfOptimizing.Get() {
								return sc.cfCanceling.Get()
							}
							return sc.cfBusy.Get() || sc.speedRunning.Get()
						}).
						OnClick(func() { sc.optimizeEntryAction(c) })

					ui.Show(func() bool { return sc.cfBusy.Get() || sc.cfOptimizing.Get() }, func() {
						ui.Spinner()
					})
				})
			})

			// Current entry result / status (selectable, aligned with legacy cfStatus)
			ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS)).Children(func() {
				ui.Show(func() bool { return sc.cfSnapshot.Get().Controls.Current != nil }, func() {
					ui.Text(func() string {
						cur := sc.cfSnapshot.Get().Controls.Current
						if cur == nil {
							return ""
						}
						lines := []string{
							a.tr("当前入口最新测试结果"),
							formatEntryMetricRow(*cur, a.tr),
						}
						if cur.TestedAt != "" {
							lines = append(lines, formatEntryTime(cur.TestedAt))
						}
						return strings.Join(lines, "\n")
					}).Selectable().Style(styleCaption)
				}, func() {
					ui.Show(func() bool { return sc.cfSnapshot.Get().Controls.Status != "" }, func() {
						ui.Text(func() string {
							raw := sc.cfSnapshot.Get().Controls.Status
							parts := strings.Split(raw, "\n")
							for i, p := range parts {
								parts[i] = a.tr(p)
							}
							return strings.Join(parts, "\n")
						}).Selectable().Style(styleCaption)
					}, func() {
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
					})
				})
			})

			// Live 4-step MeasurementView progress & candidate rows (aligned with legacy cfTestResults)
			ui.Show(func() bool {
				pv := sc.cfProgressView.Get()
				return sc.cfOptimizing.Get() || len(pv.Steps) > 0 || len(pv.Rows) > 0 || sc.cfStatus.Get().Message != ""
			}, func() {
				ui.Column().Style(styleMonoBox).Children(func() {
					ui.Show(func() bool { return len(sc.cfProgressView.Get().Steps) > 0 }, func() {
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(spaceSM)).Children(func() {
							ui.For(func() []cf.MeasurementStep { return sc.cfProgressView.Get().Steps }, func(st cf.MeasurementStep) string { return st.Label }, func(st cf.MeasurementStep) {
								step := st
								ui.Text(func() string {
									prefix := "○ "
									switch step.State {
									case "complete":
										prefix = "✓ "
									case "running":
										prefix = "● "
									case "failed":
										prefix = "✕ "
									}
									return prefix + a.tr(step.Label)
								}).Style(styleCaption, s.TextColor(func() s.Color {
									switch step.State {
									case "complete":
										return s.Palette.Success
									case "running":
										return s.Palette.Accent
									case "failed":
										return s.Palette.Danger
									default:
										return colorNativeMuted
									}
								}))
							})
						})
					})

					ui.Show(func() bool {
						return sc.cfProgressView.Get().Summary != "" || sc.cfStatus.Get().Message != "" || sc.cfStatus.Get().Stage != ""
					}, func() {
						ui.Text(func() string {
							if sum := sc.cfProgressView.Get().Summary; sum != "" {
								return sum
							}
							st := sc.cfStatus.Get()
							if st.Message != "" {
								return st.Message
							}
							if st.Total > 0 {
								return fmt.Sprintf("%s (%d/%d · %.1f Mbps)", st.Stage, st.Candidate, st.Total, st.Mbps)
							}
							return st.Stage
						}).Selectable().Style(styleCaption)
					})

					ui.For(func() []cf.MeasurementRow { return sc.cfProgressView.Get().Rows }, func(r cf.MeasurementRow) string { return r.ID }, func(r cf.MeasurementRow) {
						row := r
						ui.Text(func() string { return formatEntryMetricRow(row, a.tr) }).Selectable().Style(styleMonoMuted)
					})
				})
			})

			// Recent Entry History (reverse chronological, aligned with legacy renderEntryHistory)
			ui.Show(func() bool { return len(sc.cfSnapshot.Get().Controls.History) > 0 }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS)).Children(func() {
					ui.Text(a.trFn("最近入口记录")).Style(styleCaption)
					ui.For(func() []client.EntryHistoryRow {
						h := sc.cfSnapshot.Get().Controls.History
						rev := make([]client.EntryHistoryRow, len(h))
						for i := range h {
							rev[i] = h[len(h)-1-i]
						}
						return rev
					}, func(item client.EntryHistoryRow) string {
						return item.At + "|" + item.Transition + "|" + item.Outcome
					}, func(item client.EntryHistoryRow) {
						row := item
						ui.Column().Style(s.Width(s.Fill), s.Padding(6, 0), s.Gap(2)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
								ui.Text(formatEntryTime(row.At)).Style(styleMonoMuted)
								ui.Text(func() string { return a.tr(row.Outcome) }).Style(styleBody)
								if row.Reason != "" {
									ui.Text(func() string { return a.tr(row.Reason) }).Style(styleCaption)
								}
							})
							ui.Text(func() string {
								parts := make([]string, 0, 4)
								if row.Transition != "" {
									parts = append(parts, row.Transition)
								}
								if row.Metrics != nil {
									if row.Metrics.Location != "" {
										parts = append(parts, row.Metrics.Location)
									}
									if row.Metrics.Download != nil {
										parts = append(parts, fmt.Sprintf("%s %.2f Mbps", a.tr("下载"), *row.Metrics.Download))
									}
									if row.Metrics.Upload != nil {
										parts = append(parts, fmt.Sprintf("%s %.2f Mbps", a.tr("上传"), *row.Metrics.Upload))
									}
								}
								return strings.Join(parts, " · ")
							}).Selectable().Style(styleCaption)
						})
					})
				})
			})

			// Candidates collapsible (fallback direct apply when candidates are present)
			ui.Show(func() bool { return len(sc.cfStatus.Get().Candidates) > 0 }, func() {
				ui.Collapsible(a.trPeek("候选入口列表"), sc.cfHistoryOpen, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS)).Children(func() {
						ui.For(func() []string { return sc.cfStatus.Get().Candidates }, func(ip string) string { return ip }, func(ip string) {
							candidateIP := ip
							ui.Row().Style(styleKVRow).Children(func() {
								ui.Text(candidateIP).Selectable().Style(styleMono)
								ui.Button(a.trFn("应用")).
									Style(styleCompactBtn).
									Disabled(func() bool { return sc.cfBusy.Get() }).
									OnClick(func() { sc.applyCandidateIP(c, candidateIP, sc.cfStatus.Peek().TestedAt) })
							})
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

			// Target selector dropdown popover + Start / Cancel buttons (aligned with legacy macOS selector)
			ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
				ui.Text(a.trFn("测试链路")).Style(styleCaption)
				ui.Popover(
					ui.Button("").
						Label(a.trFn("测试链路")).
						Style(styleNativeSelectTrigger).
						Disabled(func() bool { return sc.speedRunning.Get() }).
						OnClick(func() { sc.speedPopoverOpen.Set(!sc.speedPopoverOpen.Peek()) }).
						Children(func() {
							ui.Text(func() string { return speedTestTargetSummary(sc.speedTargets.Get(), a.tr) }).
								Style(s.NoWrap(true), s.MaxLines(1))
							ui.Icon(iconChevronDown).Style(s.FontSize(12), s.TextColor(colorNativeMuted))
						}),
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
							ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(spaceXS, 0, 0, 0)).Children(func() {
								ui.Button(a.trFn("完成")).
									Style(styleCompactBtn).
									OnClick(func() { sc.speedPopoverOpen.Set(false) })
							})
						})
					},
				)

				ui.PrimaryButton(a.trFn("开始测速")).
					Style(stylePrimaryBtn).
					Disabled(func() bool {
						return sc.speedRunning.Get() || sc.cfBusy.Get() || sc.cfOptimizing.Get() || len(sc.speedTargets.Get()) == 0
					}).
					OnClick(func() { sc.startSpeedTest(c) })

				ui.Show(func() bool { return sc.speedRunning.Get() }, func() {
					ui.Button(a.trFn("取消测速")).
						Style(styleSecondaryBtn).
						Disabled(func() bool { return sc.speedStatus.Get().Stage == "restoring" }).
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
					}).Selectable().Style(styleMonoMuted)
				})
			})
		})
	})
}
