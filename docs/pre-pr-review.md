# FnCPN MyGo 迁移 Pre-PR 六维总检报告

- **分支与范围**：`feat/mygo`（基于 `0cb5daaf`，累计 35+ 本地提交，涵盖 PoC → Phase 1 → 4 轮体验反馈 → 知识沉淀 → 细节修正）
- **审计范围**：只审计、不改业务代码、不删除文件、不执行 `git commit`
- **总体结论**：核心业务代码洁净（0 条 `TODO/FIXME/HACK`、0 处硬编码密钥或 `/Users/` 路径、0 项 `internal/` 协议破坏性变更，全量 `go build`/`go test -race` 全绿），具备提 PR 的代码质量基础；第 6 维日志审计无阻塞提 PR 项（0 处热路径刷屏、0 处敏感凭据泄露，与现有桌面壳薄客户端基线一致，另有 5 项非阻塞可观测性增强建议留待后续迭代）。**提 PR 前建议 Owner 拍板处理 3 项卫生问题**：
  1. 清理已入库的 `docs/e2e-screenshots/`（401 张 PNG、42 MB）及过程态 E2E 流水账文档，避免污染主干 git 历史体积；
  2. 决定 8 个临时证据 harness（`zz_*_test.go`，4,198 行，含 `zz_r4f_e2e_test.go` 中的 `TestMain`）的去留（建议保留核心断言并迁移至正式测试后删除 `zz_*`）；
  3. 确认本地未跟踪二进制（`apps/shared/mygo/mygo`、`mygo.exe`）加入 `.gitignore`，并明确 `cn.rectcircle.fncpn.mygo` Bundle ID 与 macOS 自启 plist 的升级迁移策略。

---

## 维度 1：代码洁净度与兼容性审计

### 1.1 脏逻辑、临时 Hack、死代码与 TODO/FIXME 清单

| 类别 | 位置 | 现状说明 | 建议（删/留/改） |
| --- | --- | --- | --- |
| TODO / FIXME / HACK / XXX | `apps/shared/mygo/` 全目录 | 扫描结果 **0 条** | 无需处理 |
| 临时截图/E2E 证据 harness（8 个文件，共 4,198 行） | `apps/shared/mygo/zz_expfb_shots_test.go` (586)、`zz_option_a_shots_test.go` (468)、`zz_r4_e2e_test.go` (787)、`zz_r4b_e2e_test.go` (584)、`zz_r4c_e2e_test.go` (407)、`zz_r4d_e2e_test.go` (541)、`zz_r4e_e2e_test.go` (460)、`zz_r4f_e2e_test.go` (365) | 门控较干净：PNG 仅 `FNCPN_SHOT_DIR` 设置时落盘；但 `zz_r4f_e2e_test.go:24-29` 定义了包级 `TestMain`（`FNCPN_FAKE_DESKTOP=1` 切入 `apptest.Run`），且 8 个文件体量占全包测试代码近半，多为阶段性验收证据 | **改/删**：将唯一性高的回归断言（如 `zz_r4f` 假桌面窗口定位）迁移至正式测试文件并独立管理 `TestMain`，其余 7 个过程截图 harness 在 PR 前删除或归档 |
| 截图辅助门控 | `apps/shared/mygo/interaction_polish_test.go:528` | 读取 `FNCPN_SHOT_DIR`，未设置时 `t.Skip`，不影响常规门禁 | **留**（或随截图 harness 一并收敛） |
| 开发期 AI Skill 副本 | `apps/shared/mygo/.agents/skills/mygo-skills/`（`SKILL.md`、`agents/openai.yaml`） | 开发期框架参考 skill 随工作区入库 | **删**（不属于产品源码或仓库规范文档） |
| 运行期环境变量开关 | `main.go:50,120,204,221,272`、`ipc_client.go:35`、`daemon_darwin.go:56` | `FNCPN_CLIENT_SOCKET`（隔离 socket 调试，同时禁用 `StateKey` 防污染生产窗口状态）、`FNCPN_LANG` / `MYGO_LOCALE`（显式语言覆盖） | **留**（设计合理，默认空值无副作用） |
| `go vet` / 死代码检查 | `apps/shared/mygo/...` | `go vet ./...` 0 告警；所有文件均参与构建或测试，无明显未引用死模块 | 无需处理 |

### 1.2 旧数据、旧配置与 Daemon 协议向后兼容核对

- **Daemon IPC 协议（无破坏性变更）**：
  - `git diff` 核对显示 `internal/` 下除 `internal/server/web/index.html` 增补 50 行 i18n 文案外，**零 Go 代码改动**。
  - `apps/shared/mygo/ipc_client.go` 直接复用 `internal/ipc`、`internal/client`、`internal/model`，Unix Domain Socket（`defaultPlatformSocketPath()`）与 Windows Named Pipe（`\\.\pipe\FnCPN.Client.v1.<session>`）与旧版 100% 一致。
- **Daemon LaunchAgent 兼容（一致）**：
  - `daemon_darwin.go:19,74` 使用既有 `cn.rectcircle.fncpn.client` 与 `~/Library/LaunchAgents/cn.rectcircle.fncpn.client.plist`，无缝对接现有后台服务。
- **需关注的 3 项兼容/迁移点**：
  1. **macOS 开机自启机制差异**：旧版 Swift App 使用 `SMAppService.mainApp`，MyGo 版使用 `~/Library/LaunchAgents/cn.rectcircle.fncpn.ui.autostart.plist`（`platform_ops_darwin.go:37,71`）。老用户若曾开启旧版自启再安装新版，可能出现新旧双启，建议在正式替换打包阶段处理迁移或写入发布说明。
  2. **App Bundle Identifier 独立**：`apps/shared/mygo/mygo.json:3` 为 `cn.rectcircle.fncpn.mygo`（非旧版主 App ID）。开发并行期利于与生产旧版隔离；正式替代旧版前需确认是否切换回原 Bundle ID。
  3. **Go 工具链版本差**：根 `go.mod` 为 `go 1.27.0`，`apps/shared/mygo/go.mod` 为 `go 1.27.5`，CI/发布机需保证 Go ≥ 1.27.5。
- **多端本地化增量同步**：`localization/messages.json`、`scripts/sync-localizations.py` 及 macOS / Wails / HarmonyOS / Server Web 同步新增 ~48–50 条文案，纯增量无旧键删除。

---

## 维度 2：架构与模块边界总览

### 2.1 `apps/shared/mygo` 模块分层与调用关系（文字图）

```text
[Entry & Lifecycle]   main.go ──▶ lifecycle.go (windowHost / mygoWindowHost)
                         │
                         ├──▶ [View Layer] view_main.go / view_login.go / view_settings.go
                         │         └──▶ components.go / theme.go / icons.go / resources.go
                         │                   (仅订阅 ui.Signal & 触发回调，不直连 IPC/OS)
                         │
                         ├──▶ [Controller / State] app.go (主状态机/watch/刷新/深链/托盘同步)
                         │                         settings_controller.go (链路/CF/测速流式状态机)
                         │         └──▶ [Pure Logic] logic_settings.go / logic_deeplink.go / authorization.go
                         │
                         └──▶ [Sub-Window & Platform Adapters]
                                   ├── admin.go (管理后台独立 WebView：EphemeralSession + Untrusted + 主窗锚点定位)
                                   ├── ipc_client*.go (Unix Socket / Windows Named Pipe)
                                   ├── daemon_*.go (LaunchAgent / Windows 服务拉起)
                                   ├── platform_ops_*.go (开机自启/通知/打开目录与浏览器)
                                   ├── tray*.go (状态栏托盘与菜单)
                                   └── window_flush_*.go (macOS 遮挡态重绘补偿)
```

- **边界与依赖评估**：
  - View 层严格通过 `ui.Signal` 读状态、通过 Controller 方法派发动作，**无逆向依赖或越权直连 IPC/系统调用**。
  - 平台差异均通过 Go build tag（`*_darwin.go`、`*_windows.go`、`*_other.go`）收口到适配层，跨平台构建干净（macOS `CGO_ENABLED=0` 与 `GOOS=windows GOARCH=amd64` 均直接通过）。
  - 轻微可优化项：`app.go`（1,328 行）与 `settings_controller.go`（1,304 行）偏长，当前职责清晰、测试覆盖充分，暂不构成 PR 阻塞，后续可按子域拆文件。

### 2.2 数据与持久化存储设计

| 数据类型 | 存储位置 | 写方 / 读方 | 说明 |
| --- | --- | --- | --- |
| 账号凭据、隧道/链路/CF 配置 | 本地 `fncpn` daemon（既有路径） | daemon 读写，MyGo 仅通过 IPC 读写 | 客户端零明文凭据落盘 |
| 主窗 / 设置窗位置尺寸 | MyGo 内置窗口状态存储（`StateKey`: `"main"` / `"settings"`） | MyGo 框架自动读写 | 设置 `FNCPN_CLIENT_SOCKET` 时清空 `StateKey`，防止测试实例污染生产窗口位置 |
| 管理后台窗口位置 | 运行期动态锚定主窗 `win.Position()` | `admin.go` 每次 `Open()` 读取 | 有锚点时显式 `StateKey=""`，避免旧持久化坐标覆盖；无锚点时回退 `"admin"` |
| 管理后台 WebView 会话 | 内存临时会话 `mygo.NewEphemeralSession()` | WebView 运行期 | 关闭窗口即销毁，不写磁盘 Cookie/缓存 |
| 系统托盘位置 | 系统托盘持久化（`cn.rectcircle.fncpn.tray`） | `tray_darwin.go` / `tray_other.go` | 与主 App 解耦 |
| 开机自启项 | macOS `~/Library/LaunchAgents/cn.rectcircle.fncpn.ui.autostart.plist` / Windows `HKCU\...\Run` | `platform_ops_*.go` | 仅由用户切换设置页自启开关写入 |

### 2.3 Ownership 合理性

- 整体归属清晰：`apps/shared/mygo` 独立 Go module，完整封装客户端 UI、状态机、平台适配与测试；`internal/` 保持核心网络与 daemon 归属，未被 GUI 迁移反向侵入。

---

## 维度 3：文档收敛与过程态清理清单（草案，待 Owner 确认后执行）

> 说明：本清单仅列建议，未执行任何删除。

### 3.1 建议长期保留（价值持久）

| 路径 | 保留理由 |
| --- | --- |
| `docs/README.md` | 仓库文档总索引 |
| `apps/shared/mygo/AGENTS.md` | MyGo 客户端精简开发护栏与铁律（27 行） |
| `docs/mygo-migration-guardrails.md` | 迁移永久护栏、门禁与反模式清单 |
| `docs/adr/000-*.md` ~ `004-*.md`（5 篇） | UI 风格、静默反馈、不过度增强、MyGo 框架暗坑的永久架构决策记录 |
| `docs/mygo-migration-plan.md` | 总体迁移路线与阶段规划文档 |
| `docs/mygo-manual-e2e-acceptance.md` | 提 PR / 发版前人工端到端验收剧本 |
| `docs/pre-pr-review.md` | 本次 Pre-PR 六维总检报告 |

### 3.2 建议过程态清理（PR 前裁剪，减轻仓库与评审负担）

| 路径 | 规模 | 清理理由 |
| --- | --- | --- |
| `docs/e2e-screenshots/` | **401 个 PNG，42 MB** | 历史 10+ 轮过程验收截图，极大膨胀 git 仓库体积，PR 合并后无长期维护价值 |
| `docs/ui-style-proposals/` | 6 个文件，1.2 MB | 3 套 UI 视觉比选草案（HTML/PNG）与动画审计，方案 A 已定稿并沉淀至 ADR-001 |
| `docs/mygo-phase0-e2e.md`、`docs/mygo-phase1-e2e.md`、`docs/mygo-option-a-speedtest-e2e.md` | 3 个文件（含大量 `/tmp/` 过程日志与逐轮复测流水账） | 阶段性 E2E 过程记录，关键结论已沉淀到 ADR 与护栏单测 |
| `docs/mygo-phase1-parity.md`、`docs/mygo-phase1-ui-design.md`、`docs/mygo-phase1-ui-style-options.md`、`docs/mygo-parity-reaudit.md`、`docs/mygo-interaction-reaudit.md` | 5 个文件 | 迁移期对齐核对与多轮复审草稿，随 Phase 1 与 Round 4 完成已转为历史过程态 |
| `apps/shared/mygo/.agents/skills/mygo-skills/` | 2 个文件 | 开发期 AI 工具 skill 副本，非项目产品文档 |
| `apps/shared/mygo/zz_*_test.go`（8 个文件） | 4,198 行 | 过程截图/E2E 证据 harness；建议抽取唯一断言进正式单测后清理 |

---

## 维度 4：安全、隐私与依赖卫生

### 4.1 敏感信息与路径扫描

- **密钥 / Token / 凭据**：`apps/shared/mygo/` 非测试源码扫描 **0 命中**；无任何真实账号、密码、Token、私钥或内部域名入库。
- **本机绝对路径（`/Users/...`、`/home/...`、`/tmp/...`）**：
  - `apps/shared/mygo/` 产品源码（非测试）：**0 处**硬编码 `/Users/`、`/home/` 或 `/tmp/`。
  - `apps/shared/mygo/main_test.go:502,1182,1537,1542` 仅在单元测试中使用 `/tmp/fncpn-mygo-*.sock` 与 `/tmp/test.sock`（属正常测试隔离路径）。
  - `apps/shared/mygo/zz_r4e_e2e_test.go:189` 注释及 `docs/mygo-*-e2e.md` 含 `/tmp/...` 过程记录，无 `/Users/<username>` 隐私路径泄露。

### 4.2 构建产物与大二进制卫生

- `git ls-files` 确认 `apps/shared/mygo/build/`（16 MB）、`apps/shared/mygo/mygo`（20 MB）、`apps/shared/mygo/mygo.exe`（22 MB）**均未被 git 跟踪**。
- **整改建议**：
  1. `apps/shared/mygo/.gitignore` 当前仅忽略 `/build/`、`/.mygo/`、`mygo_windows_*.syso`，建议补充 `/mygo` 与 `/mygo.exe`，防止开发者误 `git add` 20 MB+ 构建产物；
  2. `docs/e2e-screenshots/`（42 MB）目前已入库，强烈建议在推送 PR 前按维度 3 清单移除。

### 4.3 `apps/shared/mygo/go.mod` 依赖审计

- **直接依赖（共 2 项，极简无冗余）**：
  - `github.com/egoist/mygo v1.0.0-beta.13`（桌面 UI 与 WebView 运行时，另有 `tool github.com/egoist/mygo/cmd/mygo`）
  - `github.com/rectcircle/fn-connect-private-network v0.0.0`（`replace => ../../..` 本地核心包）
- **间接依赖**：全部由上述 2 个直接依赖自然传递（`purego`、`typesetting`、`websocket`、`wgctrl`、`go-winio` 等），无多余第三方引入。
- **依赖风险提示**：`mygo` 当前为 `v1.0.0-beta.13` 预发布版，后续升级需保持 `invariants_test.go` 与 `round4_test.go` 回归护栏。

### 4.4 测试环境变量的生产影响评估

- `FNCPN_SHOT_DIR`、`FNCPN_FAKE_DESKTOP`：**仅存在于 `*_test.go`**，完全不编入生产二进制，对生产零影响。
- `FNCPN_CLIENT_SOCKET`、`FNCPN_LANG`、`MYGO_LOCALE`：位于生产代码入口，但仅在显式注入环境变量时生效；默认环境下完全走标准 socket 与 OS 系统语言，无安全或稳定性风险。

---

## 维度 5：人工验收剧本

- **验收剧本路径**：`docs/mygo-manual-e2e-acceptance.md`
- **当前运行状态**：客户端（`/tmp/FnCPN-r4.app`）已由统筹启动并在主屏可见，对接真实 `fncpn` daemon；请 Owner 按剧本顺序依次完成主窗状态区、诊断信息区（红色错误/弹性加高/复制）、刷新反馈、登录与 2FA、设置与测速（含动画显隐）、管理后台（主窗锚点定位 + 无白屏）全链路终审。

---

## 维度 6：可观测性与日志规范审计

### 6.1 现状与四项核心指标评估

对 `apps/shared/mygo/` 下全部 29 个非测试 Go 源码文件逐一审计：

| 审计项 | 现状 | 评估 |
| --- | --- | --- |
| 日志覆盖总量 | 全包仅 **2 处**标准日志：`main.go:266`（`log.Printf("mygo tray init failed: %v", err)`）与 `main.go:303`（`log.Fatal(err)`） | 与既有桌面壳（`apps/shared/wails` 3 处、`apps/shared/fyne` 1 处）基线一致，核心网络日志由 `fncpn` daemon 承载；但 GUI 侧独立状态机与平台调用在 `.app` 启动时缺乏落盘日志 |
| 核心链路状态迁移 | 连接/断开（`app.go:762-799`）、登录/2FA（`app.go:884-950`）、管理后台（`app.go:339-420`、`admin.go:139-193`）、CF 入口与测速（`settings_controller.go:695-722, 851-931, 1109-1175`）均 **0 处状态迁移日志** | 依赖 daemon 日志回溯 RPC，GUI 本地状态（`busy` 拦截、WebView 加载/跨源拦截、深链解析）不可观测 |
| 异常路径与吞错 | 用户主动操作错误大多通过 UI 信号透出，流式 JSON 解码错误（`logic_settings.go:134-137, 173-176`）显式返回；但存在 **5 类静默丢弃或无日志错误点**（详见 6.2） | 无空 `catch` 大面积吞错，但静默路径在排障时缺少线索 |
| 高频热路径防刷屏 | `view_*.go`、`components.go`、`window_flush_*.go`、`watchLoop`（`app.go:576-620`）、流式测速/优选回调（`settings_controller.go:877-901, 1132-1140`）均为 **0 日志** | **通过**，无渲染/轮询/流式刷屏；后续补日志须对 `watchLoop` 2s 重试做边沿去重 |

### 6.2 分级问题清单

#### 阻塞提 PR（0 项）

- 无。当前实现与仓内旧桌面端薄客户端日志基线一致，无热路径刷屏、无明文凭据打印、核心用户操作错误均有界面反馈，不阻塞 Phase 1 提 PR。

#### 非阻塞建议（5 项，建议后续迭代按序补齐）

1. **核心状态迁移缺少 GUI 侧结构化日志与文件落盘**
   - **位置**：`main.go:198-305`、`app.go:339-420, 762-799, 884-950`、`settings_controller.go:695-722, 851-931, 1109-1175`、`admin.go:139-193`
   - **现象**：仅 2 处 `log` 输出到 stderr；macOS `.app` 双击启动后 stderr 不落盘，连接/断开、登录结果、测速与 CF 优选起止、管理后台开关均无本地记录。
   - **建议**：引入轻量 `log/slog` 写入日志目录（`~/Library/Logs/FnCPN/ui.log` 等，带体积上限轮转），仅记录状态迁移起止、终态与耗时；严格脱敏，禁止记录密码、访问码、2FA 码或代理 URL 中的鉴权 query。
2. **后台诊断刷新与设置加载存在静默吞错**
   - **位置**：`app.go:709-711`（`readDiagnosticsAsync`）、`settings_controller.go:220-228`（`loadAll` 中 `entryErr`）、`settings_controller.go:231-233`（已有 `FNID` 时的 `cfErr`）
   - **现象**：`MethodDiagnose` 失败直接 `return`，`fetchEntrySelection` 失败无 `else` 处理，导致诊断信息或入口策略静默停留在旧快照且无任何日志。
   - **建议**：保持不打扰 UI 的同时补充 `slog.Warn`（含方法名与错误码）；`watchLoop`（`app.go:601-618`）仅在「连通→失联」及「失联→恢复」边沿各记一次日志，避免 2s 重试刷屏。
3. **管理后台跨源导航拦截与外部 `fncpn://` 深链解析失败静默丢弃**
   - **位置**：`admin.go:163-167`（`OnWillNavigate`）、`app.go:1192-1195`（`handleExternalAuthURI`）
   - **现象**：非同源导航直接 `e.PreventDefault()`、深链解析失败直接 `return`，无任何观测记录，用户反馈「管理后台点链接无反应」或「外部授权没拉起」时难以定位。
   - **建议**：分别记录 `slog.Warn`，仅输出脱敏后的 `scheme://host`（剥离 query/token）及失败原因。
4. **启动初始化与系统通知错误以 `_` 静默忽略**
   - **位置**：`main.go:200, 208`、`app.go:89`、`platform_ops_darwin.go:93, 108`、`platform_ops_windows.go:81, 97`
   - **现象**：`loadLocalizationCatalog`/`loadEmbeddedCatalog`、`RegisterURLScheme("fncpn")`、`MkdirAll` 及 `NewNotification(...).Show()` 的返回错误均被 `_` 忽略，本地化退化或深链注册失败无感知。
   - **建议**：对上述失败路径记录 `slog.Warn`（保留当前降级行为不阻断启动）。
5. **退出清理与托盘图标更新失败无日志留痕**
   - **位置**：`app.go:259, 462, 836, 966, 1186`、`daemon_darwin.go:118, 120`、`tray.go:283`、`tray_darwin.go:167`
   - **现象**：退出停 daemon（`MethodShutdown` / `launchctl bootout`）、取消挂起授权、托盘 `SetIcon` 均以 `_ =` 忽略错误。
   - **建议**：维持退出路径 best-effort 不阻塞的原则，对 `launchctl bootout`、`MethodShutdown` 与 `tray.SetIcon` 失败补充 `slog.Warn`，便于排查残留 daemon 或托盘图标异常。
