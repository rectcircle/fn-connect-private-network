package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) loginPanelView(c *ui.Context) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
		// Top navigation strip: clean ghost back button (top-left, separated from title)
		ui.Show(func() bool {
			return a.needTwofa.Get() || (!a.loginRequired.Get() && !needsLoginState(a.status.Get().State))
		}, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Show(func() bool { return a.needTwofa.Get() }, func() {
					uiLabeledIconButton(
						iconArrowLeft,
						a.trFn("上一步"),
						a.trFn("上一步"),
						false,
						func() bool { return a.busy.Get() },
						func() { a.backToCredentials(c) },
						styleNativeBackBtn,
					)
				}, func() {
					uiLabeledIconButton(
						iconArrowLeft,
						a.trFn("返回"),
						a.trFn("返回连接详情"),
						false,
						func() bool { return a.busy.Get() },
						func() { a.cancelLogin(c) },
						styleNativeBackBtn,
					)
				})
			})
		})

		// Title & step context
		ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS)).Children(func() {
			ui.Text(func() string {
				if a.needTwofa.Get() {
					return a.tr("验证码")
				}
				return a.tr("登录并连接")
			}).Style(styleLoginTitle)
		})

		// Inline danger banner for auth errors
		ui.Show(func() bool { return a.loginMessage.Get() != "" }, func() {
			uiBanner(toneDanger, a.loginMessage)
		})

		// Recessed form surface
		ui.Column().Style(styleLoginSurface).Children(func() {
			// Credentials step
			ui.Show(func() bool { return !a.needTwofa.Get() }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
					uiFormField(func() string { return "FN Connect ID" }, func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
							fnInput := ui.TextInput(a.fnID).
								Placeholder(a.trPeek("例如 home-nas")).
								OnSubmit(func() {
									if strings.TrimSpace(a.fnID.Peek()) != "" && !a.busy.Peek() && !a.detectingAccessCode.Peek() {
										a.detectAccessCodeAction(c)
									}
								}).
								Label("FN Connect ID").
								Style(s.Grow(1), s.Height(34), s.Radius(radiusInput))
							fnInput.OnFocusLeave(func() {
								if strings.TrimSpace(a.fnID.Peek()) != "" && !a.busy.Peek() && !a.detectingAccessCode.Peek() {
									a.detectAccessCodeAction(c)
								}
							})
							ui.Button(a.trFn("自动检测")).
								Style(styleNativeActionBtn, s.Height(34)).
								Disabled(func() bool { return a.busy.Get() || a.detectingAccessCode.Get() }).
								OnClick(func() { a.detectAccessCodeAction(c) })
						})
					})

					uiFormField(a.trFn("用户名"), func() {
						ui.TextInput(a.username).
							Placeholder(a.trPeek("fnOS 用户名")).
							Label(a.trPeek("用户名")).
							Style(styleLoginInput)
					})

					uiFormField(a.trFn("密码"), func() {
						ui.TextInput(a.password).
							Password(true).
							Placeholder(a.trPeek("fnOS 密码")).
							OnSubmit(func() { a.submitLogin(c) }).
							Label(a.trPeek("密码")).
							Style(styleLoginInput)
					})

					ui.Show(func() bool { return a.needAccessCode.Get() }, func() {
						uiFormField(a.trFn("访问码"), func() {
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
				ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
					uiFormField(a.trFn("验证码"), func() {
						ui.TextInput(a.twofaCode).
							Placeholder(a.trPeek("6 位 OTP")).
							OnSubmit(func() { a.submitLogin(c) }).
							Label(a.trPeek("验证码")).
							Style(styleLoginInput)
					})
					ui.Checkbox(a.trustDevice, a.trPeek("信任此设备")).Style(styleClickable)
				})
			})
		})

		// Full-width Primary CTA
		uiLabeledIconButton(
			iconArrowRight,
			a.trFn("登录并连接"),
			a.trFn("登录并连接"),
			true,
			func() bool { return a.busy.Get() || !a.daemonReachable.Get() },
			func() { a.submitLogin(c) },
			styleLoginPrimaryBtn,
		)
	})
}
