# MyGo Phase 0 桌面端 E2E 测试 Case 清单

- **适用范围**：`apps/shared/mygo/`（Phase 0.1–0.4 桌面最小闭环，对应 `docs/mygo-migration-plan.md` 方案 A 验证门槛）
- **安全红线**：
  - 严禁 kill / 重启 / 停止宿主机真实 FnCPN daemon 或操作其 LaunchAgent（`cn.rectcircle.fncpn.client`）。
  - 所有断连/故障注入/模拟登录类测试一律使用隔离假 daemon + `FNCPN_CLIENT_SOCKET=/tmp/...` 独立 Unix Socket。
  - 只读联调真实 daemon 时仅允许调用 `status`、`diagnose`、`watch-client-status`（不触发 `connect`/`disconnect`/`logout`）。

---

## 一、Phase 0.1：本地 IPC 闭环与原生登录

| 编号 | 名称 | 前置条件 | 步骤 | 预期结果 | 优先级 | 自动化方式 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| E2E-01 | 真实 daemon 只读状态订阅 | 本机真实 FnCPN daemon 运行中 | 1. 启动 MyGo 客户端连接默认 socket；2. 观察主界面状态卡与诊断字段 | 1. 正确展示当前连接态（如 `DIRECT` / `RELAY` / `LOCAL` / `PAUSED`）、链路类型、隧道地址、NAS IP、网卡与 MTU、DNS 状态；2. 不触发任何写操作 | P0 | 脚本 + GUI 手动（`FNCPN_LIVE_PROBE=1 go test` 已覆盖 IPC 只读探针） | 严禁对真实 daemon 执行断连/登出 |
| E2E-02 | 连接 / 断开 / 重检 / 刷新操作闭环 | 隔离假 daemon 初始状态 `PAUSED`，含 `alice @ home-nas` | 1. 点击「连接」；2. 观察状态变为 `DIRECT`；3. 点击「重新检测」与「刷新」；4. 点击「断开连接」 | 1. 依次向 daemon 发送 `connect`、`retry`、`status`/`diagnose`、`disconnect`；2. 主按钮文案随状态在「连接」/「断开连接」间切换，执行期间按钮置灰防重入 | P0 | headless（`TestStatusSubscriptionAndActions`）+ GUI 假 daemon | 覆盖 `continue-remote` 局域网等待分支 |
| E2E-03 | 原生登录：访问码自动探测与两步挑战（Access Code + 2FA OTP） | 隔离假 daemon 返回 `UNCONFIGURED`，模拟开启访问码与 2FA | 1. 启动后自动弹出原生登录表单；2. 输入 FN Connect ID 点击「自动检测」；3. 仅输入账号密码提交（触发 `ACCESS_CODE_REQUIRED`）；4. 补填访问码提交（触发 `TWO_FACTOR_REQUIRED`）；5. 填错 OTP 再填正确 OTP 并勾选「信任此设备」提交 | 1. 自动显示访问码输入框并提示；2. 挑战阶段复用同一 `requestId`（仅一次 `authorization-begin`）；3. 每次提交后立即清空密码/访问码/OTP 内存信号；4. 登录成功后自动关闭登录页并刷新主状态 | P0 | headless（`TestNativeLoginWithAccessCodeAnd2FA`）+ GUI 假 daemon | 验证错误提示准确、无明文残留 |
| E2E-04 | 登录取消与后台授权清理 | 隔离假 daemon 处于 `TWO_FACTOR_REQUIRED` 待挑战态 | 1. 点击登录页「取消」 | 1. 发送 `authorization-cancel` 清理待定会话；2. 隐藏访问码/OTP 区域并清空输入 | P1 | headless + GUI 假 daemon | — |

---

## 二、回归专题：Daemon 断连→恢复与 UI/托盘刷新

| 编号 | 名称 | 前置条件 | 步骤 | 预期结果 | 优先级 | 自动化方式 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| E2E-05 | Daemon 断开→恢复后 UI 与托盘完整刷新（含空 watch status 兜底） | 隔离假 daemon 监听 `/tmp/...sock`，初始 `PROBING` → `DIRECT (utun99)` | 1. 确认 UI 显示 `DIRECT` 与 `utun99`；2. 停止假 daemon；3. 观察 UI 显示「客户端服务不可用」且托盘切为 `attention`；4. 在同一 socket 重启假 daemon（首次 `watch-client-status` 仅返回 `generation` 不带 `status`，由 `diagnose` 返回 `DIRECT`）；5. 依次推送 `PROBING` → `RELAY (cloudflare)` → `DIRECT` | 1. 断连期间 UI 展示不可用横幅、托盘切 `attention`；2. 恢复后 `watch-client-status` 自动重订阅且 `diagnose` 补齐状态，UI 恢复显示 `DIRECT (utun99)`、错误横幅清除、托盘切回 `connected`；3. 后续 `PROBING`→`RELAY`→`DIRECT` 持续刷新，不卡在 `Checking` / `尚未连接` | P0 | headless（`TestWatchReconnectAndDiagnoseReconcile`）+ GUI 假 daemon | **本轮 bug 回归核心用例** |
| E2E-06 | 窗口离屏/遮挡与重新聚焦刷新验证（macOS 遮挡节流规避） | 隔离假 daemon 运行中，`FNCPN_CLIENT_SOCKET` 已设置 | 1. 启动测试实例确认窗口落在当前主屏可见区（不继承历史副屏 `x=-1220` 坐标）；2. 将窗口完全遮挡后在假 daemon 推送状态变更；3. 将窗口切回前台激活（Focus） | 1. 隔离实例未继承离屏坐标；2. 遮挡期间托盘图标/菜单已同步最新状态；3. 窗口切回前台后 `OnFocus` 触发刷新且 UI 显示最新状态（若仍因系统遮挡未触发 `SurfaceShown`，点击窗口内任意区域立即重绘） | P1 | GUI 手动 / 自动化脚本 | 区分应用 bug 与 macOS `NSWindowOcclusionStateVisible` 帧挂起 |
| E2E-07 | 隔离 socket 启动不触碰宿主机 LaunchAgent | 设置 `FNCPN_CLIENT_SOCKET=/tmp/not-listening.sock`（尚未启动假 daemon） | 1. 启动 MyGo 客户端；2. 检查宿主机 `~/Library/LaunchAgents/cn.rectcircle.fncpn.client.plist` 与真实 daemon PID | 1. 客户端展示服务不可用并进入 `watchLoop` 重试；2. 未修改 LaunchAgent plist、未调用 `launchctl bootstrap/kickstart` | P0 | 脚本 + 日志检查 | 隔离安全红线验证 |

---

## 三、Phase 0.2：菜单栏托盘与窗口生命周期

| 编号 | 名称 | 前置条件 | 步骤 | 预期结果 | 优先级 | 自动化方式 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| E2E-08 | 菜单栏 4 态模板图标与菜单联动 | 隔离假 daemon 依次推送 `PAUSED`、`PROBING`、`DIRECT`、`ERROR`、断连 | 1. 观察菜单栏托盘图标与菜单项文案 | 1. 托盘图标按 `offline` / `working` / `connected` / `attention` 切换；2. 菜单项包含「打开 FnCPN」、状态只读项、主操作、重新登录、管理后台、「退出」且禁用态与当前状态一致 | P0 | headless（`TestTrayStatusIconsAndTransitions`）+ GUI 手动目视 | macOS 模板图标需适配深浅色菜单栏 |
| E2E-09 | 关闭主窗口隐藏到托盘 & Dock 策略切换 | MyGo 主窗口可见 | 1. 点击窗口关闭按钮（红色关闭钮）；2. 观察进程、Dock 图标与菜单栏托盘；3. 从托盘点击「打开 FnCPN」 | 1. 主窗口隐藏、进程存活、watch 循环继续运行；2. 无管理后台窗口时 Dock 图标隐藏（`ActivationPolicyAccessory`）；3. 点击「打开 FnCPN」恢复 Dock 图标（`ActivationPolicyRegular`）并聚焦主窗口 | P0 | headless（`TestWindowCloseToTrayAndExplicitQuit`）+ GUI 手动 | — |
| E2E-10 | 显式退出清理且不误杀外部 daemon | MyGo 连接外部已运行的假 daemon | 1. 从托盘菜单点击「退出」（或 `Cmd+Q`） | 1. 取消 watch/auth 订阅、关闭已打开的管理后台窗口、销毁托盘、进程干净退出；2. 外部假 daemon 仍保持运行（未收到 `shutdown-client-daemon`） | P0 | headless（`TestWindowCloseToTrayAndExplicitQuit`）+ GUI 脚本 | — |

---

## 四、Phase 0.3：管理后台代理 WebView

| 编号 | 名称 | 前置条件 | 步骤 | 预期结果 | 优先级 | 自动化方式 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| E2E-11 | 管理后台 `admin-proxy` 合法环回地址打开与会话隔离 | 假 daemon 对 `admin-proxy` 返回合法本地环回地址（`127.0.0.1:<port>/app/fncpn`） | 1. 在主界面或托盘点击「管理后台」；2. 观察新开独立 WebView 窗口；3. 关闭主窗口保持管理后台打开，再关闭管理后台 | 1. 仅放行 `127.0.0.1` 环回 HTTP/HTTPS 且有效端口；2. WebView 使用独立临时会话（`NewEphemeralSession`）与 `Untrusted: true`；3. 管理后台打开期间保持 Dock 图标，全部窗口关闭后恢复 `ActivationPolicyAccessory` | P0 | headless（`TestAdminProxyWebViewFlow`）+ GUI 手动 | — |
| E2E-12 | 管理后台非环回地址拒绝与鉴权过期回退登录 | 假 daemon 分别返回非环回地址（如 `10.0.0.5:45123`）与 `AUTH_REQUIRED` 错误 | 1. 点击「管理后台」触发非环回地址；2. 点击「管理后台」触发 `AUTH_REQUIRED` | 1. 非环回地址被 `validateAdminURL` 拒绝并弹出错误横幅，不打开 WebView；2. `AUTH_REQUIRED` 时自动唤起主窗口登录页并提示「管理后台登录已过期」，不影响现有隧道 | P0 | headless（`TestValidateAdminURL` + `TestAdminProxyWebViewFlow`） | — |

---

## 五、Phase 0.4：i18n / 品牌资源 / 深浅色主题 / 构建与跨平台

| 编号 | 名称 | 前置条件 | 步骤 | 预期结果 | 优先级 | 自动化方式 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| E2E-13 | 中英文切换与单一源同步校验 | 仓库干净或含最新改动 | 1. 运行 `python3 scripts/sync-localizations.py --check`；2. 分别以 `FNCPN_LANG=zh-Hans` 与 `FNCPN_LANG=en` 启动（及运行期切换 locale） | 1. 同步校验通过且 `wails`/`fyne`/`macos`/`harmonyos`/`web` 零副作用；2. 中文与英文界面文案及托盘菜单完整切换，无未翻译 key | P0 | headless（`TestLocalizationSwitchChineseAndEnglish`）+ 脚本 | — |
| E2E-14 | 深浅色系统主题跟随 | macOS 系统外观切换或无头 `TesterOptions{Dark: true}` / `SetDark` | 1. 浅色模式下观察主界面背景/卡片/文字对比度；2. 切换深色模式再切回浅色 | 1. 背景、卡片表面、边框与次要文字随系统外观即时切换，对比度清晰无硬编码色块 | P1 | headless（`TestDarkAndLightThemeFollowing`）+ GUI 手动 | — |
| E2E-15 | 零 CGO 测试、静态检查与 macOS `.app` / Windows `.exe` 打包 | macOS ARM64 开发机，Go 1.27.5 | 1. 在 `apps/shared/mygo` 运行 `go test -race ./...`、`CGO_ENABLED=0 go test ./...`、`go tool mygo vet .`；2. 运行 `go tool mygo build -skip-dmg -skip-installer -platform darwin/arm64,windows/amd64`；3. 根仓库运行 `go test -short ./...` | 1. 全部单测与 vet 通过；2. 零 CGO 产出已签名 `FnCPN.app`（含 `AppIcon.icns`、`Status-*.png`、`en.json`、`CFBundleIdentifier=cn.rectcircle.fncpn.mygo`）与 `FnCPN.exe`；3. 根仓库无回归 | P0 | 脚本自动化 | 验证后清理 `apps/shared/mygo/build/` |

---

## 六、已知不覆盖项及原因

以下项目受本机环境或 Phase 0 范围限制，**不在本阶段 E2E 阻塞范围内**，已登记转入 Phase 1 实机验收：

1. **真实 fnOS NAS + 访问码 + 2FA 端到端登录**：本机无测试用开启访问码/2FA 的独立 fnOS NAS 账号，且不得影响现网已登录的真实 daemon 会话；当前通过假 daemon 覆盖完整状态机与 IPC 协议往返。
2. **Windows 10/11 实机运行时验证**：当前宿主机为 macOS ARM64，仅完成了 Windows Named Pipe（`\\.\pipe\FnCPN.Client.v1.<session>`）与 `daemon_windows.go` 代码对齐及零 CGO 交叉编译（`amd64`/`arm64`）；Direct3D 11 渲染、WebView2 临时会话/自签证书放行、Win32 托盘、Named Pipe 同会话 SID 校验、以及现有 MSI 升级维护关闭协议（`FnCPN.NativeWindow` / `WM_QUERYENDSESSION`）需在真实 Windows 机器验证。
3. **打包 `.app` 的 LaunchAgent 冷启动安装与卸载**：涉及改写 `~/Library/LaunchAgents/cn.rectcircle.fncpn.client.plist` 与 `launchctl bootstrap/bootout`，与宿主机正在运行的真实 FnCPN daemon 冲突，违反隔离红线；留待独立干净 macOS 环境或 Phase 1 打包集成测试验证。
4. **真实 fnOS 管理后台页面视觉交互验收**：需在已登录图形桌面会话中连接真实 NAS 管理后台，人工确认自签证书页加载、页面内跳转与关闭后 Cookie 隔离。
