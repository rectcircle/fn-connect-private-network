# MyGo 框架调研与多端 UI 收敛迁移方案

状态：指引性文档（非详细执行文档；执行细节、验收状态与排期记录在 Orca Item 与仓库外各阶段 E2E 报告中）。调研基线：2026-12-14，目标开发分支：`feat/mygo`。进度：Phase 0 桌面 PoC 验证已完成（2026-12-18）、Phase 1 桌面 UI 对齐已完成、Phase 2 macOS 与 Windows 正式迁移及旧桌面 UI 清理已完成；Phase 3（Linux 与移动端）待后续按需启动。

本文汇总对 [egoist/mygo](https://github.com/egoist/mygo) 框架的版本调研、与 FnCPN 现有架构的逐端适配评估、UI 收敛目标以及分阶段落地与验证门槛。遵循 [项目布局](project-layout.md) 与 [版本与兼容性](versioning-and-compatibility.md) 约束，调研结论与方案草稿不代表目标平台已完成验收。

## 1. 背景与目标

FnCPN 共享核心（认证、版本准入、选路、WireGuard 隧道、恢复状态机等）已统一沉淀在 `internal/`，但当前客户端 UI 仍分散维护 **5 套实现**：

| 当前 UI 工程 | 技术栈 | 覆盖平台 |
| --- | --- | --- |
| `apps/macos` | Swift / AppKit + WKWebView | macOS（默认发布） |
| `apps/windows` | C++ Win32 + WebView2 | Windows |
| `apps/shared/wails` | Wails v2 + HTML/CSS/JS（GTK3 / WebKitGTK 4.1） | Linux（及 macOS 可选） |
| `apps/shared/fyne` | Fyne（Go）+ Java VpnService / Swift PacketTunnel 桥接 | Android、iOS / iPadOS |
| `apps/harmonyos` | ArkTS / ArkUI + N-API + `go-hmos` | HarmonyOS |

目标是评估引入 **MyGo** 替代其可覆盖端的 UI，将多端 UI 维护成本收敛至 **2～3 套**，同时不破坏既有进程隔离边界、IPC 协议、数据 schema 与升级兼容契约。

### 本期范围决策

- **决策日期**：2026-12-17（Owner 拍板）
- **本期范围**：仅实施 **方案 A**（MyGo 桌面端优先合并 macOS + Windows，保留 `apps/shared/fyne` 移动端，长期保留 `apps/harmonyos` 原生 ArkUI）。
- **长期目标**：**方案 B**（含 Android / iOS 移动端探针与 2 套 UI 终态收敛）列为长期目标，不在本期推进。
- **执行边界**（2026-12-26 更新）：本期推进桌面端 **Phase 0（最小 PoC 验证，已完成）** 与 **Phase 1（UI 与功能完全对齐）**；**Phase 2（桌面端正式迁移）** 与 **Phase 3（Linux 与移动端）** 延后至后续阶段视业务需求再启动。Owner 裁定（2026-12-26）：Phase 2 **不等待 MyGo 1.0 GA**，可在 beta 版上推进，以自测无严重问题为发布门槛，不依赖上游发版节奏。

## 2. MyGo 框架现状与版本选择

### 2.1 框架现状（截至 2026-12-14）

- **最新版本**：`v1.0.0-beta.13`（2026-12-13 发布），近期处于日更级高频迭代（`beta.4` → `beta.13`），主要聚焦 1.0 引擎回归修复与性能优化，尚未发布 RC 或正式 GA。
- **核心架构**：
  - 要求 **Go 1.27+**（与本仓库根 `go.mod` 当前的 `go 1.27.0` 一致）。
  - 同一应用可同时承载 **GPU 自绘原生 UI**（`package ui`，macOS Metal / Windows Direct3D 11 / Linux Vulkan / iOS Metal / Android OpenGL ES）与 **系统 WebView**（WKWebView / WebView2 / WebKitGTK / Android WebView），天然契合 FnCPN「原生主窗口与设置页 + WebView 承载 fnOS 管理后台」的形态。
  - **桌面端零 CGO**（通过 `purego` / `syscall` 调用原生 API）；**移动端走 CGO + Swift/Kotlin 宿主**。
  - 1.0 版本使用 Signals 响应式模型重写了原生 UI 引擎（`package ui`），内置 `ui.Router`、桌面托盘与菜单、移动 `PresentSheet`、触控手势与无障碍支持。

### 2.2 为什么不选 `0.11.x`

MyGo 早在 `v0.10.0`（PR #940）就合入了 iOS/Android 后端，`v0.11.0` / `v0.11.1` 也支持移动端，且 Linux 端仍使用 GTK 3（兼容 Debian 12 / Ubuntu 22.04）。但新接入不建议基于 `0.11.x` 起步：

1. **升级 1.0 成本过高**：`0.11.1` 到 `1.0` 视图层几乎完全重写，即便有 `mygo migrate-ui` 仍会遗留大量手工迁移点。
2. **本项目依赖的关键移动端能力在 `1.0.0-beta` 才补齐**：包括未签名 IPA 构建（`ios.distribution: "unsigned"`）、Android 本地明文代理白名单（`android.cleartextLocalhost`）、`Power.KeepRunning`、原生底部弹窗 `PresentSheet`，以及修复 `0.11.0/0.11.1` 在部分 Android GLES 3.0 机型（60 varying 上限）黑屏的问题（#2687 / #3061）。
3. **上游维护方向**：`1.0` 正式发布后 `0.x` 将迅速停止维护。

**选型结论**：PoC 验证直接基于 **`v1.0.0-beta.13`** 起步；正式生产端替换待 `egoist/mygo` 发布 **`1.0.0` 正式版（或 API 冻结的 RC）** 后实施。（2026-12-26 Owner 更新裁定：桌面端 Phase 2 不再等待 GA/RC，beta 自测无严重问题即可推进；移动端门槛维持另行评估。）

## 3. 逐端可行性与硬约束分析

| 平台 | MyGo 1.0 支持度 | 关键约束与改造边界 |
| --- | --- | --- |
| **macOS** | 高（直接可用） | 最低 macOS 13+，与本项目一致。支持 Metal 原生 UI + WKWebView、菜单栏托盘、`LSUIElement` / `ActivationPolicyAccessory`（关窗隐藏 Dock 常驻菜单栏）、`.pkg` 打包与 ad-hoc 签名。继续通过 Unix Socket 连现有 LaunchAgent / LaunchDaemon 双 daemon。 |
| **Windows** | 高（直接可用） | 支持 Windows 10/11（x64 / arm64）。原生 UI 使用 Direct3D 11（不强依赖 WebView2 即可启动），管理后台按需开启 WebView2。可直接替换 `apps/windows` 200KB+ C++ Win32 代码，沿用 Named Pipe / DPAPI、Go 核心与现有 MSI 安装维护流程。 |
| **Linux** | 中（存在硬门槛） | **阻塞 1**：1.0 强制 **GTK 4.14+** 与 **WebKitGTK 6.0**，无法运行在当前支持的 **Debian 12**（GTK 4.8）与 **Ubuntu 22.04 LTS**（GTK 4.6）。<br>**阻塞 2**：官方仅支持 **x64 / arm64**，不支持本项目 1.1.8 新增的 **新世界 LoongArch64（`loong64`）**。 |
| **iOS / iPadOS** | 中（需 PoC 验证） | 支持 Metal 原生 UI + WKWebView、`ios.distribution: "unsigned"` 未签名 IPA，配置项原生支持 `ios.extensions` 将预构建 Network Extension（`.appex`）拷入 `PlugIns/` 并独立签名。**约束**：MyGo 默认最低 **iOS 17.0**（本项目当前为 15.0）；需保留现有 `PacketTunnel` 扩展与 `apps/ios/go`，通过 Swift native module 桥接 `NETunnelProviderManager`、App Group 与日志桥。 |
| **Android** | 中（需 PoC 验证） | 支持 OpenGL ES UI + Android WebView、`arm64`/`x86_64` APK、`android.cleartextLocalhost` 本地代理，插件机制支持通过 `mygo-plugin.json` 向 `AndroidManifest.xml` 注入 `<application>` 片段。**核心风险**：需验证自定义 `VpnService` 在系统后台冷启动（Activity 未打开）时，能否与 MyGo 宿主共用同一 Go runtime（`libmygo.so`）且不触发 UI 初始化冲突。 |
| **HarmonyOS** | 不支持 | 上游 Issue #2576 已明确回复暂不支持（Go 官方无 `GOOS=openharmony`、需维护第三套 ArkTS/N-API 宿主、缺乏实体设备与 CI 模拟器）。**必须独立保留 `apps/harmonyos`**。 |

## 4. UI 收敛方案对比

### 方案 A：务实收敛至 3 套 UI（推荐优先推进）

- **第 1 套：MyGo 桌面 UI** → 优先合并 **macOS + Windows**，砍掉维护成本最高的 Swift/AppKit 与 Win32 C++ 两套原生界面；
  - 若产品接受提高 Linux UI 包门槛至 GTK 4.14+（如 Debian 13 / Ubuntu 24.04+ / Fedora / Arch）且仅支持 x64/arm64（旧发行版与 LoongArch64 保留无头 Core 或短期冻结旧 Wails），则 **Linux 也可并入此套**。
- **第 2 套：Fyne 移动 UI** → 短期保留 `apps/shared/fyne`，不动已验证稳定的 Android `VpnService` 与 iOS `PacketTunnel` 生命周期，待 1.0 GA 且移动端 PoC 跑通后再决定是否迁入 MyGo。
- **第 3 套：HarmonyOS 原生 UI** → 长期保留 `apps/harmonyos`（ArkUI）。

### 方案 B：终态收敛至 2 套 UI（MyGo 全端 + 鸿蒙 ArkUI）

- **第 1 套：MyGo 全端 UI** → 一套 Go 原生 UI（响应式布局 + 桌面托盘/窗口 + 移动底栏/Sheet/手势）覆盖 **macOS + Windows + Linux + iOS + Android** 五端，底层仍复用 `internal/` 与各端薄原生桥。
- **第 2 套：HarmonyOS 原生 UI** → 保留 `apps/harmonyos`。

**达成方案 B 需满足的前置条件**：
1. Linux 端明确接受放弃 Debian 12 / Ubuntu 22.04 与 LoongArch64 的图形 UI 包（仍可继续提供纯 Go Core 无头包）；
2. iOS 端接受最低系统版本抬升至 iOS 17+（或验证可安全下调），并跑通 `ios.extensions` 打包未签名 IPA 与重签真机连接；
3. Android 端 PoC 验证 `VpnService` 插件化接入、单进程共享 Go runtime 与系统回收后 Service 冷启动恢复。

## 5. 目录规划与架构边界约束

遵循 [项目布局](project-layout.md) 与 [版本与兼容性](versioning-and-compatibility.md)：

- **源码归属**：MyGo 共享应用工程拟置于 `apps/shared/mygo/`，保持独立 Go module（避免将 GUI 依赖污染到根 module 或 `internal/`），复用 `internal/client`、`internal/model`、`assets/branding` 与 `localization/`。
- **不改核心运行边界**：
  - 桌面端继续保持「UI 进程 ↔ 普通用户 daemon ↔ 特权 daemon」的权限隔离，UI 只做命令提交、状态展示与管理 WebView 承载。
  - 移动端继续保持唯一活动 Manager 归属系统 VPN 宿主（Android `VpnService` / iOS `PacketTunnel`），不引入桌面双 daemon。
- **兼容性红线**：不改变既有远程版本准入、本地 IPC 协议、持久化数据 schema、Bundle ID、服务名、Keychain/Keystore 命名空间及安装升级路径；目录重构与框架替换分开提交，每次只推进单一目标平台。

## 6. 分阶段实施路线与验证门槛

> **本期执行范围（2026-12-17 决策，2026-12-18 更新）**：本期按方案 A 仅推进桌面端 **Phase 0（最小 PoC，已完成）** 与 **Phase 1（UI 与功能完全对齐）**；移动端可行性探针与 Phase 3 列为长期目标，暂不在本期实施。

### Phase 0：最小 PoC 验证（当前 `1.0.0-beta` 期）

不改动正式发布链路，在 `feat/mygo` 分支内完成以下技术验证：

1. **桌面最小闭环（macOS / Windows）**：
   - 验证 MyGo 原生 UI 连接现有本地 IPC（Unix Socket / Named Pipe）展示状态、触发连接/断开与登录流程；
   - 验证菜单栏 / 系统托盘行为（关窗隐藏 Dock / 托盘常驻、显式退出清理）；
   - 验证通过本机 HTTP 代理打开 fnOS 管理后台 WebView（含自定义证书信任链路与会话隔离）；
   - 验证中英文渲染、深浅色主题跟随与安装/覆盖升级包体大小。
2. **移动端可行性探针（若规划推进方案 B）**：
   - **Android**：验证通过 `mygo-plugin.json` 注册自定义 `VpnService`，确认 Activity 关闭不断连与 Service 冷启动拉起 Go 核心无冲突；
   - **iOS**：验证 `ios.extensions` 打包现有 `PacketTunnel.appex` 生成未签名 IPA，并通过重签工具安装到真机验证隧道与 App Group 通信。

### Phase 1：UI 与功能完全对齐（产品化，2026-12-18 新增）

Phase 0 验证的是技术可行性；本阶段把 MyGo 桌面 UI 从"能跑通的 PoC 切片"补齐为"具备正式替换条件的产品形态"：与旧 macOS / Windows UI 功能完全对齐，并建立独立设计语言（不再是 MyGo 默认组件堆砌）。

- **先交付、后开工（Owner 审过才进编码）**：
  1. **功能 parity 清单**：旧 UI（`apps/macos` Swift、`apps/windows` C++）功能全量盘点 vs MyGo 现状，逐项标注"补齐 / 有意不做 / 延后"，交 Owner 审定；
  2. **UI 设计提案**：布局、组件、配色、深浅色、中英文的视觉规范，Owner 审批通过后才开始写码。
- **实施**：编码 Worker 按审定清单补功能、重做 UI。交付物分层——功能逻辑与 IPC 对接放在非 UI 代码，UI 组件隔离，控制 MyGo beta→GA 视图层变化带来的返工面。
- **验收方向**（详细标准记录在阶段执行文档 / Item，不在本文展开）：parity 清单逐项闭环（实现或 Owner 签字豁免）；视觉验收凭截图对照设计提案；E2E case 扩展到 parity 与视觉维度，case 清单仍按双视角流程产出。
- **边界**：本阶段可在 `1.0.0-beta.13` 上推进；真机运行时、打包/安装/升级验收仍留在 Phase 2。

### Phase 2：桌面端正式迁移（不卡 GA：beta 版自测无严重问题即可发布，Owner 2026-12-26 裁定）

按「收益最高、风险可控」顺序逐端替换并单独验收（2026-12-26 Owner 裁定调整为 **macOS 优先**——本机可实机验收；Windows 顺延）：

1. **macOS 优先**：替换 `apps/macos` Swift/AppKit 默认 UI，验证 PKG 安装/覆盖升级、Homebrew Cask 流程与 Apple Silicon / Intel 双架构实机验收。**✅ 已完成（2026-12-26 Owner 实机验收全部通过）**：PKG 打包链路默认 MyGo、Bundle ID 参数化（ADR-005）、SMAppService 自启对齐、覆盖升级与卸载重装验证通过；Intel 真机与 Cask 真实发布留 Release 时验证；
2. **Windows 跟进**：替换 `apps/windows` C++ Win32 UI，保留现有 MSI 升级维护协议、Named Pipe 权限校验与历史版本兼容测试（需 Windows 真机/CI 环境）。

### Phase 3：Linux 与移动端决策落地

- **Linux**：依据届时发行版生命周期与产品策略，决定是否将 Linux UI 迁至 MyGo（GTK 4.14+ / x64+arm64），并明确 Debian 12 / Ubuntu 22.04 / LoongArch64 的支持边界（Core-only 或保留冻结版 Wails）。
- **Android / iOS**：仅在 Phase 0 移动端探针全部通过真机验收后，再启动 `apps/shared/fyne` → `apps/shared/mygo` 替换，并完成全部移动端发布前真机门槛（冷启动、切网、锁屏恢复、DNS、覆盖升级保留身份）。
