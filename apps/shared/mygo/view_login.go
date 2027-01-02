package main

import (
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

		// Inline danger banner for auth errors (with actionable web login link for TWO_FACTOR_SETUP_REQUIRED)
		ui.Show(func() bool { return a.loginMessage.Get() != "" }, func() {
			ui.Show(func() bool { return a.twofaSetupURL.Get() != "" }, func() {
				ui.Column().Style(styleBannerFor(toneDanger), s.Gap(spaceSM)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(spaceSM)).Children(func() {
						ui.Text(toneGlyph(toneDanger)).Style(s.FontSize(12), s.TextColor(toneColor(toneDanger)))
						ui.Text(a.loginMessage).Style(styleCaption)
					})
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(spaceSM), s.Padding(0, 0, 0, 20)).Children(func() {
						ui.Text(a.twofaSetupURL).Selectable().Style(styleMonoMuted)
						uiLabeledIconButton(
							iconExternalLink,
							a.trFn("打开 fnOS 登录页"),
							a.trFn("在浏览器中打开 fnOS 网页登录页"),
							false,
							nil,
							func() { a.openTwofaSetupURL() },
							styleNativeAccentOutlineBtn,
						)
					})
				})
			}, func() {
				uiBanner(toneDanger, a.loginMessage)
			})
		})

		// Credentials step (2-column grid: 104px label + 14px gap + input)
		// Field order aligned 1:1 with legacy FnCPNApp.swift & screenshot 6:
		// FN Connect ID -> 访问码 (conditional) -> 用户名 -> 密码
		ui.Show(func() bool { return !a.needTwofa.Get() }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
				ui.Row().Style(styleLoginRow).Children(func() {
					ui.Text("FN Connect ID").Style(styleLoginLabel)
					fnInput := ui.TextInput(a.fnID).
						Placeholder(a.trFn("例如 home-nas")).
						OnSubmit(func() {
							a.scheduleAccessCodeProbe(c)
						}).
						Label("FN Connect ID").
						Style(styleLoginInput)
					fnInput.FocusBind(a.loginFocus, "fnID")
					fnInput.OnFocusLeave(func() {
						a.scheduleAccessCodeProbe(c)
					})
				})

				ui.Show(func() bool { return a.needAccessCode.Get() }, func() {
					ui.Row().Style(styleLoginRow).Children(func() {
						ui.Text(a.trFn("访问码")).Style(styleLoginLabel)
						ui.TextInput(a.accessCode).
							Password(true).
							Placeholder(a.trFn("fnOS 访问码")).
							OnSubmit(func() { a.submitLogin(c) }).
							Label(a.trFn("访问码")).
							Style(styleLoginInput).
							FocusBind(a.loginFocus, "accessCode")
					})
				})

				ui.Row().Style(styleLoginRow).Children(func() {
					ui.Text(a.trFn("用户名")).Style(styleLoginLabel)
					ui.TextInput(a.username).
						Placeholder(a.trFn("fnOS 用户名")).
						Label(a.trFn("用户名")).
						Style(styleLoginInput).
						FocusBind(a.loginFocus, "username")
				})

				ui.Row().Style(styleLoginRow).Children(func() {
					ui.Text(a.trFn("密码")).Style(styleLoginLabel)
					ui.TextInput(a.password).
						Password(true).
						Placeholder(a.trFn("fnOS 密码")).
						OnSubmit(func() { a.submitLogin(c) }).
						Label(a.trFn("密码")).
						Style(styleLoginInput).
						FocusBind(a.loginFocus, "password")
				})
			})
		})

		// 2FA challenge step
		ui.Show(func() bool { return a.needTwofa.Get() }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
				ui.Row().Style(styleLoginRow).Children(func() {
					ui.Text(a.trFn("验证码")).Style(styleLoginLabel)
					ui.TextInput(a.twofaCode).
						Placeholder(a.trFn("6 位 OTP")).
						OnSubmit(func() { a.submitLogin(c) }).
						Label(a.trFn("验证码")).
						Style(s.Width(140), s.Height(30), s.Radius(radiusInput)).
						FocusBind(a.loginFocus, "twofa")
				})
				ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, 0, 118), s.Align(s.Center)).Children(func() {
					ui.Checkbox(a.trustDevice, a.trPeek("信任此设备")).Style(styleClickable)
				})
			})
		})

		// Action buttons left-aligned to match legacy FnCPNApp.swift & screenshot 6
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(12), s.Padding(2, 0, 0, 0)).Children(func() {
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
				uiLabeledIconButton(
					iconArrowLeft,
					a.trFn("上一步"),
					a.trFn("上一步"),
					false,
					func() bool { return a.busy.Get() },
					func() { a.backToCredentials(c) },
					styleNativeActionBtn,
				)
			})

			ui.Show(func() bool {
				return !a.needTwofa.Get() && !a.loginRequired.Get() && !needsLoginState(a.status.Get().State)
			}, func() {
				uiLabeledIconButton(
					iconArrowLeft,
					a.trFn("返回连接详情"),
					a.trFn("返回连接详情"),
					false,
					func() bool { return a.busy.Get() },
					func() { a.cancelLogin(c) },
					styleNativeActionBtn,
				)
			})
		})
	})
}
