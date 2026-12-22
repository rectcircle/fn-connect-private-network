package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) loginPanelView(c *ui.Context) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
		// Title (aligned 1:1 with legacy macOS FnCPNApp.swift: no extra card or subtitle)
		ui.Text(func() string {
			if a.needTwofa.Get() {
				return a.tr("验证码")
			}
			return a.tr("登录 fnOS")
		}).Style(styleLoginTitle)

		// Inline danger banner for auth errors
		ui.Show(func() bool { return a.loginMessage.Get() != "" }, func() {
			uiBanner(toneDanger, a.loginMessage)
		})

		// Credentials step (2-column grid: 104px label + 14px gap + input)
		ui.Show(func() bool { return !a.needTwofa.Get() }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
				ui.Row().Style(styleLoginRow).Children(func() {
					ui.Text("FN Connect ID").Style(styleLoginLabel)
					fnInput := ui.TextInput(a.fnID).
						Placeholder(a.trPeek("例如 home-nas")).
						OnSubmit(func() {
							if strings.TrimSpace(a.fnID.Peek()) != "" && !a.busy.Peek() && !a.detectingAccessCode.Peek() {
								a.detectAccessCodeAction(c)
							}
						}).
						Label("FN Connect ID").
						Style(styleLoginInput)
					fnInput.OnFocusLeave(func() {
						if strings.TrimSpace(a.fnID.Peek()) != "" && !a.busy.Peek() && !a.detectingAccessCode.Peek() {
							a.detectAccessCodeAction(c)
						}
					})
				})

				ui.Row().Style(styleLoginRow).Children(func() {
					ui.Text(a.trFn("用户名")).Style(styleLoginLabel)
					ui.TextInput(a.username).
						Placeholder(a.trPeek("fnOS 用户名")).
						Label(a.trPeek("用户名")).
						Style(styleLoginInput)
				})

				ui.Row().Style(styleLoginRow).Children(func() {
					ui.Text(a.trFn("密码")).Style(styleLoginLabel)
					ui.TextInput(a.password).
						Password(true).
						Placeholder(a.trPeek("fnOS 密码")).
						OnSubmit(func() { a.submitLogin(c) }).
						Label(a.trPeek("密码")).
						Style(styleLoginInput)
				})

				ui.Show(func() bool { return a.needAccessCode.Get() }, func() {
					ui.Row().Style(styleLoginRow).Children(func() {
						ui.Text(a.trFn("访问码")).Style(styleLoginLabel)
						ui.TextInput(a.accessCode).
							Password(true).
							Placeholder(a.trPeek("fnOS 访问码")).
							OnSubmit(func() { a.submitLogin(c) }).
							Label(a.trPeek("访问码")).
							Style(styleLoginInput)
					})
				})
			})
		})

		// 2FA challenge step
		ui.Show(func() bool { return a.needTwofa.Get() }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
				ui.Row().Style(styleLoginRow).Children(func() {
					ui.Text(a.trFn("验证码")).Style(styleLoginLabel)
					ui.TextInput(a.twofaCode).
						Placeholder(a.trPeek("6 位 OTP")).
						OnSubmit(func() { a.submitLogin(c) }).
						Label(a.trPeek("验证码")).
						Style(s.Width(140), s.Height(30), s.Radius(radiusInput))
				})
				ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, 0, 118), s.Align(s.Center)).Children(func() {
					ui.Checkbox(a.trustDevice, a.trPeek("信任此设备")).Style(styleClickable)
				})
			})
		})

		// Action row aligned with form inputs (narrow primary CTA + secondary back buttons)
		ui.Row().Style(s.Width(s.Fill), s.Padding(2, 0, 0, 118), s.Align(s.Center), s.Gap(8)).Children(func() {
			uiLabeledIconButton(
				iconArrowRight,
				a.trFn("登录并连接"),
				a.trFn("登录并连接"),
				true,
				func() bool { return a.busy.Get() || !a.daemonReachable.Get() },
				func() { a.submitLogin(c) },
				styleLoginPrimaryBtn,
			)

			ui.Show(func() bool { return a.needTwofa.Get() }, func() {
				ui.Button(a.trFn("上一步")).
					Style(styleNativeActionBtn).
					Disabled(func() bool { return a.busy.Get() }).
					OnClick(func() { a.backToCredentials(c) })
			})

			ui.Show(func() bool {
				return !a.needTwofa.Get() && !a.loginRequired.Get() && !needsLoginState(a.status.Get().State)
			}, func() {
				ui.Button(a.trFn("返回连接详情")).
					Style(styleNativeActionBtn).
					Disabled(func() bool { return a.busy.Get() }).
					OnClick(func() { a.cancelLogin(c) })
			})
		})
	})
}
