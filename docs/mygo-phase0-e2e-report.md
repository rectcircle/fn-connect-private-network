# MyGo Phase 0 桌面端 E2E 测试报告

- **测试日期**：2026-12-17 第 1/2 轮；2026-12-18 第 3 轮补测 E2E-01（工作区含编码 Worker 未提交修复：`apps/shared/mygo/{app.go,daemon_darwin.go,main.go,main_test.go}`）
- **被测构建**：`go tool mygo build` 于测试开始时从工作区重新构建（FnCPN 1.2.0，darwin/arm64，adhoc 签名）
- **测试方式**：headless 单测 + 隔离假 daemon（`FNCPN_CLIENT_SOCKET=/tmp/mygo-e2e/fake.sock`）GUI 验证 + 只读真实 daemon 探针（见 E2E-01 BLOCKED 说明）
- **安全红线遵守**：未 kill/重启/停止真实 FnCPN daemon 或其 LaunchAgent；未退出生产 GUI 客户端；断连/故障注入全部使用假 daemon；`~/Library/LaunchAgents/cn.rectcircle.fncpn.client.plist` 全程 md5 `25eca7eb9cca8ae3dad59750384f9da2`、mtime `Oct 27 22:25:21 2026` 未变。

## 结论

**全绿（case 级）**：15 个 case 全部 PASS、0 个 FAIL。E2E-01 已于第 3 轮补跑 PASS（见「第 3 轮补测」）；剩余 2 个 GUI 目视子项 BLOCKED（E2E-08 图标像素目视、E2E-14 系统外观切换目视，均已有 headless 替代证据）与 Phase 1 移交项，见「BLOCKED 清单」。探索性发现 1、2 已确认修复。

## Case 结果总表

| 编号 | 名称 | 结果 | 关键证据 |
| --- | --- | --- | --- |
| E2E-01 | 真实 daemon 只读状态订阅 | PASS | 第 3 轮补跑：`E2E-01-r3-main.png`、`E2E-01-r3-main-final.png`；UI 字段与 `fncpn status/diagnose` 只读输出逐项一致（详见第 3 轮补测） |
| E2E-02 | 连接/断开/重检/刷新闭环 | PASS | `E2E-02-paused-connect-label.png`、`E2E-02-disconnected.png`、daemon 日志方法序列 |
| E2E-03 | 原生登录：访问码 + 2FA 挑战 | PASS | `E2E-03-accesscode-detect.png`、`E2E-03-2fa-challenge.png`、`E2E-03-login-success-direct.png` |
| E2E-04 | 登录取消与后台授权清理 | PASS | daemon 日志 `authorization-cancel`；面板关闭回主视图 |
| E2E-05 | Daemon 断开→恢复 UI/托盘刷新 | PASS | `E2E-05-disconnected-banner.png`、`E2E-05-recovered-direct.png` |
| E2E-06 | 窗口离屏/遮挡与重新聚焦刷新 | PASS | 窗口坐标 (496,127) 主屏；后台窗口实时刷新 |
| E2E-07 | 隔离 socket 不触碰 LaunchAgent | PASS | `E2E-07-unavailable-no-launchagent-touch.png`；plist md5/mtime 未变 |
| E2E-08 | 菜单栏 4 态图标与菜单联动 | PASS | headless 图标迁移测试 PASS；托盘菜单含状态只读项（图标像素目视 BLOCKED） |
| E2E-09 | 关窗隐藏到托盘 & Dock 策略 | PASS | 关主窗（管理窗开）Dock 保持；关管理窗→Accessory；托盘「打开 FnCPN」恢复 |
| E2E-10 | 显式退出清理且不误杀外部 daemon | PASS | 托盘「退出」后进程退出；假 daemon 存活；日志无 `shutdown-client-daemon` |
| E2E-11 | 管理后台环回代理 WebView 与会话隔离 | PASS | `E2E-11-admin-webview-loaded.png`（WKWebView 加载 127.0.0.1 环回页面） |
| E2E-12 | 非环回拒绝与鉴权过期回退登录 | PASS | `E2E-12-nonloopback-rejected.png`、`E2E-12-authrequired-login-fallback.png` |
| E2E-13 | 中英文切换与单一源同步校验 | PASS | `sync-localizations.py --check` exit 0；`E2E-13-lang-en.png`、`E2E-13-lang-zh.png` |
| E2E-14 | 深浅色系统主题跟随 | PASS | headless `TestDarkAndLightThemeFollowing` PASS（GUI 系统外观切换未执行，见 BLOCKED） |
| E2E-15 | 零 CGO、静态检查与打包 | PASS | race/CGO=0/vet/交叉编译/根仓库 short 全过；`build/` 已清理 |

## 各 Case 详情

### E2E-01 真实 daemon 只读状态订阅 — PASS（第 3 轮补跑，原 BLOCKED 记录保留如下）

- **现象**：本轮 dispatch 开始时（约 22:57）真实 daemon 仍为 `DIRECT/ipv6/utun6`（`fncpn status` 只读确认）。约 23:18–23:20 之间真实用户 daemon（PID 6694）与生产 GUI 客户端（/Applications/FnCPN.app）外部停止：`~/Library/Application Support/FnCPN/run/` 清空、`launchctl print gui/501/cn.rectcircle.fncpn.client` 报服务不存在。此后 E2E-01 无法执行（应用对真实 socket 只能显示「客户端服务不可用」，属预期行为而非缺陷）。
- **与测试操作的隔离证明**：本会话所有 kill/清理仅涉及测试进程（假 daemon、测试 app 实例 PID 66706/67748/68618/85713/86887/97216 等）与 `http.server 8765`；未对真实 daemon PID 6694 或生产 GUI 发过任何信号；LaunchAgent plist md5 与 mtime 全程未变；未执行任何 `launchctl bootstrap/kickstart/bootout`。
- **遗留**：~~需 Owner 恢复真实 daemon~~ 已于第 3 轮补跑 PASS（Owner 恢复 daemon 后，见「第 3 轮补测」）。

### E2E-02 连接/断开/重检/刷新闭环 — PASS

- 假 daemon 初始 `PAUSED`（alice @ home-nas）：主界面「Disconnected」、主按钮文案为「Connect」。
- 点击 Connect → daemon 日志 `METHOD connect` → UI「Connected · Direct IPv6」、主按钮切为「Disconnect」。
- 点击 Check again → `METHOD retry` → UI「Checking」；点击 Refresh → `METHOD status` 计数 +1。
- 点击 Disconnect → `METHOD disconnect` → UI「Disconnected」、主按钮切回「Connect」。
- headless `TestStatusSubscriptionAndActions` PASS（含按钮置灰防重入与 `continue-remote` 分支）。
- 证据：`docs/e2e-screenshots/E2E-02-paused-connect-label.png`、`E2E-02-disconnected.png`；`/tmp/mygo-e2e/fake.log` 方法序列（connect→status+diagnose→retry→status→disconnect）。

### E2E-03 原生登录：访问码自动探测与两步挑战 — PASS

- `UNCONFIGURED` 状态下启动自动弹出原生登录表单，FNID/用户名预填。
- 「Automatic detection」→ 提示「This NAS uses an access code. Enter it to continue.」并显示访问码输入框（`E2E-03-accesscode-detect.png`）。
- 仅账号密码提交 → `ACCESS_CODE_REQUIRED` 挑战提示；补访问码提交 → 「This account requires two-factor authentication. Enter your OTP.」+ OTP 输入框（`E2E-03-2fa-challenge.png`）。
- 错误 OTP 提交 → 「That OTP is incorrect. Try again.」；正确 OTP + 勾选「Trust this device」提交 → 登录页自动关闭、主界面刷新为「Connected · Direct IPv6」（`E2E-03-login-success-direct.png`）。
- **requestId 复用**：整轮挑战 daemon 日志仅 1 次 `authorization-begin`、4 次 `authorize-native`。
- **敏感字段清空**：每次提交后密码/访问码/OTP 信号清空（再次空密码提交被本地校验拦截，未发 daemon 调用）。
- headless `TestNativeLoginWithAccessCodeAnd2FA` PASS。

### E2E-04 登录取消与后台授权清理 — PASS

- 待挑战态（access code 提示显示中）点击「Cancel」→ daemon 日志 `METHOD authorization-cancel`，登录页关闭并回到主状态卡。
- headless 取消路径 PASS。

### E2E-05 Daemon 断开→恢复后 UI 与托盘完整刷新 — PASS（本轮 bug 回归核心）

- 假 daemon `PROBING`→推送 `DIRECT (utun99)`：窗口处于后台/非焦点时 UI 实时刷新为「Connected · Direct IPv6 / utun99」（上一轮「卡 Checking」现象已消失）。
- 停止假 daemon：UI 显示「Client service unavailable」横幅（`E2E-05-disconnected-banner.png`）。
- 同一 socket 重启假 daemon（首次 watch 仅返回 generation 不带 status）：`diagnose` 补齐状态，UI 恢复「Connected · Direct IPv6」、横幅清除（`E2E-05-recovered-direct.png`）；daemon 日志确认首呼 `watch after=0`（空 status）+ `diagnose` 协调。
- 连续推送 `PROBING`→「Checking」、`RELAY (cloudflare)`→「Cloudflare tunnel」、`DIRECT`→「Connected · Direct IPv6」，持续刷新无卡顿。
- 托盘：断连期间托盘菜单状态只读项存在；图标像素目视 BLOCKED（见下）。
- headless `TestWatchReconnectAndDiagnoseReconcile`、`TestDaemonUnavailableAndRecovery` PASS。

### E2E-06 窗口离屏/遮挡与重新聚焦刷新 — PASS

- 隔离实例窗口落在主屏 (496,127,520,500)，未继承历史副屏 `x=-1220` 坐标。
- 窗口后台（非焦点、可被遮挡）期间假 daemon 推送变更仍实时反映到 UI（OnFocus/遮挡规避生效）；托盘同步见 E2E-05。
- 未执行「完全遮挡像素级」人工目视（避免抢占焦点）；headless 刷新路径 PASS。

### E2E-07 隔离 socket 启动不触碰宿主机 LaunchAgent — PASS

- `FNCPN_CLIENT_SOCKET=/tmp/mygo-e2e/not-listening.sock`（无监听）启动：UI「Client service unavailable」横幅、按钮置灰、watchLoop 重试（headless 覆盖重试退避）。
- 宿主机核查：LaunchAgent plist md5 `25eca7eb9cca8ae3dad59750384f9da2`、mtime `Oct 27 22:25:21 2026` 未变；真实 daemon PID 6694 未变（测试基线时仍存活）；无 launchctl 副作用。
- 证据：`E2E-07-unavailable-no-launchagent-touch.png`。

### E2E-08 菜单栏 4 态模板图标与菜单联动 — PASS（图标目视子项 BLOCKED）

- headless `TestTrayStatusIconsAndTransitions` PASS（offline/working/connected/attention 迁移与菜单禁用态）。
- GUI 托盘菜单实测含：打开 FnCPN、状态只读项（如「Connected · Direct IPv6」/「Client service unavailable」）、主操作（Disconnect/Connect）、重新登录、管理后台、开机自启、官网 · 捐赠、设置…、退出；断连期间管理后台项隐藏、busy 期间按钮置灰。
- **BLOCKED 子项**：4 态图标像素级目视未执行——状态项间歇性落入 macOS 菜单栏溢出区（「«」chevron），展开溢出菜单会打扰用户菜单栏，故未做；图标资源已确认打包进 bundle（`Status-{offline,working,connected,attention}(@2x).png`，E2E-15）。

### E2E-09 关闭主窗口隐藏到托盘 & Dock 策略切换 — PASS

- 管理后台窗打开时关闭主窗：主窗隐藏、进程存活、watch 循环继续、Dock 图标保持（`background only=false`）。
- 关闭管理后台窗后：应用切 `ActivationPolicyAccessory`（`background only=true`、无窗口、托盘存活）。
- 托盘「打开 FnCPN」：恢复窗口与 `ActivationPolicyRegular` 并聚焦。
- headless `TestWindowCloseToTrayAndExplicitQuit` PASS。

### E2E-10 显式退出清理且不误杀外部 daemon — PASS

- 外部假 daemon 运行中从托盘「退出」：app 进程干净退出；假 daemon 仍存活；daemon 日志退出前无 `shutdown-client-daemon`。
- headless 「explicit quit preserves externally running daemon」PASS。

### E2E-11 管理后台 admin-proxy 合法环回地址打开与会话隔离 — PASS

- 假 daemon `admin-proxy` 返回 `http://127.0.0.1:8765/app/fncpn/`：点击「管理后台」新开独立 WKWebView 窗口并成功加载环回页面（标题「FnCPN Admin」、正文「fake admin console」，`E2E-11-admin-webview-loaded.png`）。
- Dock 策略联动见 E2E-09；临时会话/`Untrusted: true` 由 headless `TestAdminProxyWebViewFlow` PASS 覆盖。
- 备注：首次以无 index 路径 `/app/fncpn`（本地测试服务器 404）打开时 WebView 显示服务器 404 错误页——属测试服务器路径问题，非应用缺陷。

### E2E-12 管理后台非环回地址拒绝与鉴权过期回退登录 — PASS

- 假 daemon 返回 `http://10.0.0.5:45123/app/fncpn`：点击「管理后台」→ 错误横幅「管理代理地址无效」，不打开 WebView 窗口（窗口列表仅主窗）。
- 假 daemon 返回 `AUTH_REQUIRED` 错误：点击「管理后台」→ 自动唤起主窗口登录页并提示「Administration session expired」，隧道状态不受影响。
- headless `TestValidateAdminURL` + `TestAdminProxyWebViewFlow` PASS。
- 备注：拒绝横幅在英文 UI 实例上显示中文——归入探索性发现 1。

### E2E-13 中英文切换与单一源同步校验 — PASS

- `python3 scripts/sync-localizations.py --check` exit 0，wails/fyne/macos/harmonyos/web 零副作用。
- `FNCPN_LANG=en` 启动：主界面与托盘菜单全英文（Open FnCPN / Connected · Direct IPv6 / Disconnect / Sign in again / Administration / Quit）。
- `FNCPN_LANG=zh-Hans` 启动：主界面全中文（重新登录 / 已连接 · IPv6 直连 / 网络链路 / 隧道地址）。
- headless `TestLocalizationSwitchChineseAndEnglish` PASS（运行期切换）。
- 证据：`E2E-13-lang-en.png`、`E2E-13-lang-zh.png`。探索性发现 1（未设 env 时主界面/托盘语言不一致）移交编码 Worker。

### E2E-14 深浅色系统主题跟随 — PASS

- headless `TestDarkAndLightThemeFollowing`（`TesterOptions{Dark: true}` / `SetDark`）PASS。
- GUI 系统外观切换未执行：切换 `AppleInterfaceTheme` 影响用户全局外观，超出「不抢占/不打扰」边界；留待 Owner 人工目视。

### E2E-15 零 CGO 测试、静态检查与 macOS .app / Windows .exe 打包 — PASS

- `go test -race ./...` ok（2.0s）；`CGO_ENABLED=0 go test ./...` ok；`go tool mygo vet .` exit 0。
- `go tool mygo build -skip-dmg -skip-installer -platform darwin/arm64,windows/amd64`：产出 `FnCPN.app`（10.7MB，含 `AppIcon.icns`、`Status-{offline,working,connected,attention}(@2x).png`、`en.json`，`CFBundleIdentifier=cn.rectcircle.fncpn.mygo`，adhoc 签名）与 `FnCPN.exe`（PE32+ x86-64 GUI）。
- 根仓库 `go test -short ./...` 全过。
- 验证后 `apps/shared/mygo/build/` 已按要求清理。

## BLOCKED 清单

1. ~~E2E-01 真实 daemon 只读联调~~：**已解除**——Owner 恢复真实 daemon 后于第 3 轮补跑 PASS（见「第 3 轮补测」）。
2. **E2E-08 托盘 4 态图标像素目视**：状态项间歇落入菜单栏溢出区，展开溢出菜单会打扰用户；headless 图标迁移测试已 PASS 作为替代证据。
3. **E2E-14 GUI 系统外观切换目视**：切换系统深浅色影响用户全局外观；headless 主题跟随测试已 PASS 作为替代证据。
4. 清单第六节既有不覆盖项（真机 fnOS NAS + 访问码/2FA 端到端登录、Windows 实机运行时、打包 .app 的 LaunchAgent 冷启动安装、真实 fnOS 管理后台视觉验收）转 Phase 1，不算 FAIL。

## 探索性补充测试发现

1. **疑似 i18n 缺陷（未设 `FNCPN_LANG` 时主界面与托盘语言源不一致）**：系统 locale 为 `zh_CN`/`zh-Hans-CN` 时，不设 `FNCPN_LANG` 启动实例：主界面渲染英文（Sign in again / Connected · Direct IPv6），而托盘菜单与部分横幅（如管理代理拒绝横幅「管理代理地址无效」）渲染中文；设 `FNCPN_LANG=en` 或 `zh-Hans` 后两者一致。复现：zh_CN 系统下直接启动 app（不带 env），对比主窗口文案与托盘菜单文案。移交编码 Worker 定位 locale 解析源。
2. **watch 连接被服务端无响应关闭时的横幅文案**：假 daemon watch 阻塞 60s 后关闭连接时，应用短暂显示「daemon returned an invalid response」横幅，约 2s 退避后自动重订阅恢复（韧性正常）；但连接关闭类错误以「invalid response」文案呈现可能误导排障，建议编码 Worker 评估文案归类（protocol vs unavailable）。
3. **菜单栏溢出**：测试机菜单栏图标较多时应用状态项间歇隐藏入溢出区（macOS 行为，非缺陷），影响自动化目视，记录备查。

## 第 2 轮复测（修复回环第 2 轮：locale 统一 + watch 对端关闭文案）

复测基于工作区最新未提交修复重新构建（`go tool mygo build`），headless 全量单测通过（含新增 `TestDefaultLocaleResolutionConsistency`、`TestDescribeErrorIPCPeerClose`）。

| 复测项 | 结果 | 证据 |
| --- | --- | --- |
| E2E-13 原缺陷场景：zh_CN 系统不设 `FNCPN_LANG`，主界面/托盘菜单/管理拒绝横幅三处语言一致（中文） | PASS | `E2E-13-r2-zh-default-main.png`、`E2E-13-r2-zh-admin-reject.png`；托盘菜单实测「打开 FnCPN / 已连接 · IPv6 直连 / 断开连接 / 重新登录 / 管理后台 / 退出」 |
| E2E-13：`FNCPN_LANG=en` 三处一致英文 | PASS | `E2E-13-r2-en-admin-reject.png`；托盘菜单实测 Open FnCPN / Connected · Direct IPv6 / Disconnect / Sign in again / Administration / Quit |
| E2E-12 回归：非环回拒绝横幅与 AUTH_REQUIRED 回退提示随 UI 语言本地化 | PASS | en：「The admin proxy returned an invalid URL.」+「Administration session expired」（`E2E-12-r2-en-authrequired.png`）；zh 默认：「管理代理地址无效」 |
| 探索性发现 2 回归：watch 对端无响应关闭 → 横幅文案 | PASS | 杀死假 daemon 后横幅显示「Client service unavailable」（英文实例），不再显示 invalid response；重启假 daemon 后约 2s 退避重订阅恢复、横幅清除 |
| E2E-05 快速回归（无副作用确认） | PASS | 后台实时刷新 PROBING→「Checking」→DIRECT→「Connected · Direct IPv6」；断连横幅与恢复清除均正常 |
| E2E-01 | 仍 BLOCKED | 真实 daemon 未恢复（仅 privileged helper 存活），按指示未尝试拉起；留待 Owner 处理后补跑 |

**第 2 轮结论**：复测项全部 PASS，原探索性发现 1（locale 不一致）与发现 2（文案归类）确认修复。整体仍为「未全绿」，唯一 case 级阻塞为 E2E-01（环境性，真实 daemon 外部停止），其余 GUI 目视子项 BLOCKED 说明不变。

## 第 3 轮补测（E2E-01 真实 daemon 只读联调）

Owner 恢复真实 daemon（daemon PID 49877、生产 GUI 49871、privileged helper 存活，launchctl 服务 running，`client.sock` 就绪）后，从当前未提交工作区重新 `go tool mygo build`，以**默认 socket**（`~/Library/Application Support/FnCPN/run/client.sock`，不设 `FNCPN_CLIENT_SOCKET`）启动测试实例（PID 51172），全程仅只读调用。

- **UI 渲染真实状态**：主界面显示「已连接 · 局域网」（daemon `state=LOCAL, path=local`）、「rectcircle @ rectcircle-mi-nuc」、「网络链路：局域网直达」（diagnose `direct.reason=local_network`）、「隧道地址 10.253.203.3/32」（`clientAddress`）、「NAS IP 192.168.71.2」（`nasAddress`）、「DNS ready · rectcircle-mi-nuc.fncpn」。与 `fncpn status` / `fncpn diagnose` 只读输出**逐项一致**；「网络接口/最近握手」显示「—」与 daemon 未提供 interface/mtu/lastHandshake 字段相符。证据：`E2E-01-r3-main.png`、`E2E-01-r3-main-final.png`。
- **只读 live 探针**：`FNCPN_LIVE_PROBE=1 go test -run TestLiveDaemonStatusReadOnly` PASS（0.07s）。
- **watch 增量订阅**：测试实例持有长连接 watch 订阅（`lsof` 确认进程 7u 号 unix socket 连接持续存活）；被动观察约 5.5 分钟（每 30s 轮询 `fncpn status`），daemon 状态稳定为 `LOCAL/local`（`updatedAt` 未变），窗口内**无自然变化发生**，按红线未主动制造变化；UI 无错误横幅、状态保持一致。watch 变更推送路径已由第 1/2 轮假 daemon 实测覆盖（E2E-05/E2E-12）。
- **红线遵守**：未发出 connect/disconnect/logout/retry 等任何写操作；未 kill/重启真实 daemon 或操作其 LaunchAgent；未退出生产 GUI。测试结束后仅终止自建的测试实例 PID 51172，复核：真实 daemon PID 49877 存活且 `launchctl print` state=running、`fncpn status` 仍为 `LOCAL/local`、生产 GUI 49871 未受影响。
- **结果**：E2E-01 **PASS**。

## 测试期间系统/daemon 状态变更与恢复

- **真实 daemon / LaunchAgent / 生产 GUI**：未做任何变更（kill/launchctl/plist 均未触碰；核查记录见 E2E-01、E2E-07 节）。真实 daemon 的外部停止非本测试造成。
- **测试残留清理**：假 daemon（`fake_daemon.py`）、本地 `http.server 8765`、全部测试 app 实例均已 kill；`/tmp/mygo-e2e/` 下假 socket 与日志随进程终止失效；`apps/shared/mygo/build/` 按 case 要求删除。
- **用户数据/配置**：未修改任何 FnCPN 配置、账号或隧道状态（真实 daemon 停止前基线为 `DIRECT/ipv6/utun6`，本轮未对其触发任何写操作）。
- **第 2 轮复测清理**：复测用 app 实例与假 daemon 均已 kill；未触碰真实 daemon/launchctl/生产客户端；工作区修复改动保持未提交。
- **第 3 轮补测清理**：测试实例 PID 51172 已终止；真实 daemon/launchctl/生产 GUI 全程只读未触碰（复核记录见第 3 轮补测节）；工作区修复改动与本报告保持未提交。