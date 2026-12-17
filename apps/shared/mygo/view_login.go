package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *app) loginPanelView(c *ui.Context) {
	uiCard(func() {
		uiSectionHeader(a.trFn("登录并连接"), func() {
			ui.Show(func() bool {
				return !a.loginRequired.Get() && !needsLoginState(a.status.Get().State)
			}, func() {
				ui.Button(a.trFn("返回连接详情")).
					Style(styleCompactBtn).
					Disabled(func() bool { return a.busy.Get() }).
					OnClick(func() { a.cancelLogin(c) })
			})
		})

		ui.Show(func() bool { return a.loginMessage.Get() != "" }, func() {
			ui.Text(a.loginMessage).Style(styleDangerTxt)
		})

		// Credentials step
		ui.Show(func() bool { return !a.needTwofa.Get() }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(spaceMD)).Children(func() {
				uiFormField(func() string { return "FN Connect ID" }, func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
						ui.TextInput(a.fnID).
							Placeholder(a.trPeek("例如 home-nas")).
							Label("FN Connect ID").
							Style(s.Grow(1), s.Radius(radiusInput))
						ui.Button(a.trFn("自动检测")).
							Style(styleSecondaryBtn).
							Disabled(func() bool { return a.busy.Get() || a.detectingAccessCode.Get() }).
							OnClick(func() { a.detectAccessCodeAction(c) })
					})
				})

				uiFormField(a.trFn("用户名"), func() {
					ui.TextInput(a.username).
						Placeholder(a.trPeek("fnOS 用户名")).
						Label(a.trPeek("用户名")).
						Style(styleInput)
				})

				uiFormField(a.trFn("密码"), func() {
					ui.TextInput(a.password).
						Password(true).
						Placeholder(a.trPeek("fnOS 密码")).
						OnSubmit(func() { a.submitLogin(c) }).
						Label(a.trPeek("密码")).
						Style(styleInput)
				})

				ui.Show(func() bool { return a.needAccessCode.Get() }, func() {
					uiFormField(a.trFn("访问码"), func() {
						ui.TextInput(a.accessCode).
							Password(true).
							Placeholder(a.trPeek("fnOS 访问码")).
							OnSubmit(func() { a.submitLogin(c) }).
							Label(a.trPeek("访问码")).
							Style(styleInput)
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
						Style(styleInput)
				})
				ui.Checkbox(a.trustDevice, a.trPeek("信任此设备"))
			})
		})

		ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
			ui.PrimaryButton(a.trFn("登录并连接")).
				Style(stylePrimaryBtn).
				Disabled(func() bool { return a.busy.Get() || !a.daemonReachable.Get() }).
				OnClick(func() { a.submitLogin(c) })

			ui.Show(func() bool { return a.needTwofa.Get() }, func() {
				ui.Button(a.trFn("上一步")).
					Style(styleSecondaryBtn).
					Disabled(func() bool { return a.busy.Get() }).
					OnClick(func() { a.backToCredentials(c) })
			})

			ui.Button(a.trFn("取消")).
				Style(styleSecondaryBtn).
				Disabled(func() bool { return a.busy.Get() }).
				OnClick(func() { a.cancelLogin(c) })
		})
	})
}
