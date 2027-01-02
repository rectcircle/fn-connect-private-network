# ADR 006：Windows 升级停机协议、命名管道对端鉴权与运行时稳定性决策

- **状态**：Accepted
- **日期**：2026-12-31

## 背景

在 Windows 端完成 MyGo 桌面迁移与实机 MSI 覆盖升级验证期间，暴露并解决了三类平台级边界问题：

1. **升级停机跨权限鉴权失败（MSI 1603）**：MSI Deferred CustomAction `StopAllUserDaemons` 以 `NT AUTHORITY\SYSTEM`（Session 0）运行 `fncpn-windows-installer.exe stop-daemons`，经命名管道连接用户会话（Session 1+）内非特权 `fncpn.exe` 客户端 daemon 发送维护停机指令。原 `internal/ipc/peer_windows.go` 使用 `OpenProcess` + `OpenProcessToken` 识别客户端，非特权进程无权打开 `LocalSystem` 进程，返回 `ERROR_ACCESS_DENIED` 后直接断管，导致安装器收到 `ERROR_BROKEN_PIPE`（`The pipe has been ended.`）并触发 MSI 1603 回滚。同时，升级已运行中的旧版未修复 daemon 时，旧进程仍沿用 `OpenProcess` 逻辑。
2. **`WM_ENDSESSION` 无窗口僵尸进程**：Windows MSI `Wix4CloseApplications` 或系统关机下发 `WM_ENDSESSION` 时，MyGo 运行时仅触发 `Terminating` 回调而未投递 `PostQuitMessage`，导致 `GetMessageW` 事件循环不退出，UI 残留为无窗口僵尸进程并阻塞安装维护。
3. **DNS 租约失效后的状态自愈**：当特权服务侧 DNS 租约因服务重启或过期失效，客户端 `renewDNS` 收到 `FailedPrecondition` 时，需自动重新申请租约并在 `ApplyDNS` 成功后清除 `lease` 型降级状态，避免长期停留在错误/降级态。

## 裁定

### 1. Windows 命名管道对端识别与三重鉴权不变量
- **客户端最小权限 QoS**：`internal/ipc/dial_windows.go` 使用 `winio.DialPipeAccessImpLevel(..., windows.GENERIC_READ|windows.GENERIC_WRITE, winio.PipeImpLevelIdentification)`，仅授予 `SECURITY_IDENTIFICATION`（严禁 `Impersonation` / `Delegation`），确保非特权服务端仅能读取对端 SID/组身份，绝对无法冒充 `LocalSystem` 访问任何内核对象或提权。
- **服务端按需冒充识别 + 先鉴权后分发**：`internal/ipc/server_windows.go` 优先沿用 `OpenProcess` 路径；仅当返回 `ERROR_ACCESS_DENIED` 时，先读取受 `MaxFrameSize` 限制的单个原始帧（满足 Windows 要求服务端读入至少 1 字节后才允许 `ImpersonateNamedPipeClient` 的约束），在**任何 JSON 解码、维护命令或业务分发前**执行 `identifyPipePeerByImpersonation`（`runtime.LockOSThread` + `ImpersonateNamedPipeClient` + `OpenThreadToken(..., openAsSelf=true)` + `defer RevertToSelf` + `GetNamedPipeClientSessionId`），并强制通过 **`pipeACLAllowsSID` → `PeerSID` → `Authorize`** 三重门校验。

### 2. MSI 升级停机严禁 `taskkill` 强杀，采用维护协议 + 旧版会话用户回退
- **禁止进程强杀**：升级停机必须通过冻结的维护 IPC 协议通知客户端 daemon 优雅退出并完成状态落盘，禁止用 `taskkill` / `TerminateProcess` 绕过协议直接强杀业务进程。
- **兼容旧版运行中 daemon 的覆盖升级**：`internal/windowsinstall/operations_windows.go` 的 `StopAllClientDaemons` 优先以 `LocalSystem` 直接调用 `ipc.StopDaemonForMaintenance`（新版 daemon 直接识别并停机）；仅当收到 `ERROR_BROKEN_PIPE` / `io.EOF` / `io.ErrUnexpectedEOF`（旧版未修复 daemon 因 `OpenProcess` 被拒而断管的特征，绝不吞掉 `PERMISSION_DENIED` 或协议拒绝）时，通过 `WTSQueryUserToken(sessionID)` + `CreateProcessAsUser`（`CREATE_NO_WINDOW`）以目标会话用户身份执行自身白名单子命令 `stop-session-daemon`，沿用同一维护 IPC 协议完成优雅停机。
- **静默升级（`/qn`）同会话 UI 优雅退出（D3 补充）**：Session 0 隔离下 MSI `Wix4CloseApplications` 无法向用户会话投递 `WM_ENDSESSION`。当 `StopAllClientDaemons` 在目标用户会话检测到运行中的 `FnCPN.UI.exe` 时，直接通过 `WTSQueryUserToken(sessionID)` + `CreateProcessAsUser`（显式绑定 `winsta0\default`）执行 `stop-session-daemon`，在用户会话内先经 `WM_QUERYENDSESSION`/`WM_ENDSESSION` 优雅关闭同会话 UI（覆盖旧版 `FnCPN.NativeWindow` 与新版 `MyGoApp`）并等待退出，再经维护 IPC 协议停机 daemon；同时改用 `CreateToolhelp32Snapshot`（`ProcessEntry32.ExeFile`）识别 `FnCPN.UI.exe` PID，规避 MSI `RemoveExistingProducts` 先行将运行中可执行文件重命名为 `C:\Config.Msi\*.rbf` 导致 `QueryFullProcessImageName` 失效的边界。

### 3. `WM_ENDSESSION` 退出闭环与 DNS 租约自愈
- **UI 会话结束退出**：`apps/shared/mygo/app.go` 的 `cleanupOnSessionEnding` 在同步清理窗口/托盘且不干扰 daemon 连接意图的前提下，必须显式调用 `host.RequestQuit()` 退出 Windows 消息循环（且保持幂等），由 `apps/shared/mygo/phase1_test.go` 护栏单测守护。
- **DNS 租约自愈**：`internal/client/dns.go` 在 `renewDNS` 遇到 `FailedPrecondition` 时自动重新申请租约，并在 `ApplyDNS` 成功后清理租约类 `degraded` 状态，由 `internal/client/dns_test.go` 守护。

## 影响与验证
- 命名管道鉴权与历史维护协议兼容由 `internal/ipc/server_windows_test.go`、`internal/windowsinstall/daemon_windows_test.go` 与 `scripts/windows/test-maintenance-compatibility.ps1`（覆盖 `v1.0.7`～`v1.0.10`、`legacy-ipc5`、`current-maintenance`、`future-ipc-99`）持续验证。
- 新→新与旧→新运行中覆盖升级路径已在 Win11 ARM64 VM 实测验证 `MSI_EXIT=0`。
