# 发布验收

本文件只保留版本级验收结论与支持边界，不记录日常部署或逐次排障。
操作命令见[开发文档](development.md)，判定依据见[版本契约](versioning-and-compatibility.md)。

## 1.1.8 LoongArch 新世界候选（2026-10-29，未发布）

当前真实草稿来自 `96c9c3628ad8ec11e58bf40fcf2ff2b15c30fcbd`：
[全平台草稿构建 40810018580](https://github.com/rectcircle/fn-connect-private-network/actions/runs/40810018580)
已成功上传并逐字节回读；26 个产品包与发布清单、校验和共 28 个资产，包含六个 LoongArch Core/UI 包。
草稿中的 LoongArch 证据级别为 `build`，**尚不能公开**。

| 目标 | 最近已完成的验收 | 边界 |
| --- | --- | --- |
| Debian forky | [40694605149](https://github.com/rectcircle/fn-connect-private-network/actions/runs/40694605149)，commit `5403993`，14 项包/完整系统检查通过 | 包升级保留真实配置和身份、普通用户 WebKit、systemd、WireGuard/重连、resolved、重装卸载；不是当前草稿的同包证据 |
| deepin 25 | [40812828549](https://github.com/rectcircle/fn-connect-private-network/actions/runs/40812828549)，产品及验证脚本均为 `96c9c36` | 精确当前草稿 DEB 哈希；Core 独立安装、依赖/ABI、VM 普通用户 UI、服务、重装与卸载；未覆盖完整网络/升级回归 |
| openEuler 24.03 LTS SP4 | [40759688694](https://github.com/rectcircle/fn-connect-private-network/actions/runs/40759688694)，commit `8486eb3` | 项目签名、Core 独立安装、依赖/ABI、VM 普通用户 UI、服务、重装卸载；非当前最终包，未覆盖完整网络/升级回归 |
| Loong Arch Linux | [40758620682](https://github.com/rectcircle/fn-connect-private-network/actions/runs/40758620682/job/123064229333)，commit `fa1d53d` | Core 独立安装、依赖/ABI、VM 普通用户 UI、服务、重装卸载；非当前最终包，未覆盖完整网络/升级回归 |

本次收尾将四个正式目标的最终包完整验收统一接入 Release，并将逐目标证据写入清单、由公开入口复核。
**该新编排尚未完成 GitHub 实跑验收；本地回归与既有历史成功不能替代它。**
下次最终草稿需以新 commit 开启 `loongarch_full_validation=true`，全部成功后才具备公开条件。
升级夹具使用当前代码和较低包版本，只证明包维护行为，不证明历史程序或 schema 迁移；首个正式 LoongArch 发布后需归档真实旧包。

Anolis 23.5 [40808530635](https://github.com/rectcircle/fn-connect-private-network/actions/runs/40808530635/job/123233118625)
未通过：签名、安装及动态链接通过，完整 VM 中 JavaScriptCore 初始化 SIGABRT；保留为显式候选，不列入支持清单和安装器。
ALT 仅有历史编译验证，不是发布基线；Fedora Remix、openSUSE LoongArch 未完成可复现的运行兼容验收。
所有模拟器结论均不代表物理 GPU、完整桌面/Wayland/托盘、polkit 弹窗、真实 fnOS 登录/OTP或历史正式协议兼容通过；不支持旧世界。

## 1.1.8 HarmonyOS 审核修复候选（2026-10-28，未发布）

- 用户提供的 1.1.7 真机 JsCrash 定位为窗口销毁后调用 `off(windowSizeChange)` 抛出 1300002。
  清理逻辑已改为可重复执行并隔离原生窗口异常；回归覆盖窗口先销毁、重复生命周期回调及 Go 停止失败后仍清理适配器。
- 应用／Ability 图标改为前景和满幅背景分层 PNG，均 1024×1024；像素检查确认背景无透明圆角或透明边距。
  应用内品牌图形保留现有布局；资源来自共享矢量，不引入新的品牌设计。
- 完整 `scripts/check-release.sh`、25 项鸿蒙 Python 测试和 ArkTS 策略／生命周期回归均通过。
- 随后已安装 1.1.8（构建号 3）到平板模拟器，用户操作两次退出后未发现新的 JsCrash；
  故障目录最新记录仍属于更新前的 1.1.7。原审核机型仍需使用新包复测。
- 普通系统 VPN 与截图产品均已完成本地 release 构建。普通候选已打包签名 APP，内部 HAP 原生代码签名及
  APP 外层签名均通过官方工具校验；这是本地 dirty 候选，未上传、未公开，不代替原真机系统的审核复测。

## 1.1.7 合入检查与 HarmonyOS 候选（2026-10-27，开发期历史记录）

新增 HarmonyOS 平台沿用既有认证、版本准入和网络协议；PATCH 不要求服务端更新。
本轮为工作树合入前检查，不是正式发布或完整历史版本验收。

- 固定 CLI/社区 Go 已完成 ARM64 共享库、ArkTS、N-API 与普通/模拟器 HAP 构建；本地 dirty 候选的外部签名及官方验签已通过，尚无干净 commit 的正式发布产物。
- 主机自动回归覆盖 IPC 帧、共享客户端、支持报告脱敏、DNS、TUN替换/回滚与真实 WireGuard 加密 UDP 往返；
  主机 TUN/protect 回调不能替代设备系统权限验证。
- HarmonyOS7 ARM64 模拟器已验证外部线程/并发、定时器/GC、HTTPS200、WSS握手与应用启动。
  此镜像缺少 `com.huawei.hmos.vpndialog`，系统 VPN 只能在具备授权组件的真机/云设备上验收。
- 用户经云设备测试已反馈系统 VPN 连接、NAS访问、私有DNS、登录/菜单/日志与多设备UI当前可用；
  PC首次状态刷新、管理后台独立窗口修正后也反馈测试通过。该反馈未逐项证明所有协议/网络组合。
- 范围为手机/折叠屏/平板/PC/2in1 API20+ ARM64；智慧屏暂不支持。
- 公开分发未签名 HAP；功能已有云真机反馈，跨账号自行调试签名安装尚未验证。

### 构建环境遗留门槛

Go 依赖变更后的 Core vendor 哈希已由首轮 Linux x64 与 ARM64 CI 实际计算并交叉核对一致，
已更新 `nix/go-hashes.json`；完整 Nix 依赖重建、源码隔离检查及两种架构的实际包构建均已在后续 CI 通过。
当前 macOS 环境无 Linux Nix builder，不将主机脚本测试视为 Nix 实际构建通过。
HarmonyOS 已接入发布资产汇总、公开与夸克镜像校验；构建工作流已改用 GitHub 托管 Ubuntu 24.04 x64、26.0.0.821 Linux CLI 社区镜像（固定 SHA256）及原固定 commit 社区 Go；只提供未签名 HAP，不需要外部签名材料。本地 macOS 保留 26.0.0.851。Linux 安装逻辑已通过离线测试；Linux 完整 HAP 构建、未签名结构核验及 CI artifact 上传已通过。当时尚未完成全平台草稿汇总；当前 1.1.8 汇总结果见本页开头，均不替代设备场景验收。

### 仍需发布验收的场景

| 场景 | 发布门槛 |
| --- | --- |
| 安装与双语 | 最终同commit签名HAP安装；中文/英文、深浅色、字号放大、输入法与复制反馈 |
| 授权 | 密码、访问码、OTP、信任设备、取消、重新登录、更换NAS与权限不足 |
| 网络与DNS | LOCAL/DIRECT/RELAY各路径、TCP/UDP、IP/私有域、DNS隔离、系统加密DNS策略、IPv6与切网 |
| 生命周期 | 锁屏/后台、扩展销毁、进程重启、网络/服务端恢复、授权撤销、VPN冲突和失败清理 |
| 多设备 | 折展/半折叠/分屏不丢连接；PC缩放、键鼠、独立后台复用/关闭与身份失效 |
| 兼容与升级 | 真实历史server准入与拒绝方向、重连重检；覆盖安装保留身份/配置/连接意图、AssetStore持久化 |
| 候选证据 | 干净commit、摘要/签名/工具链与安装日志；社区Go长期压力及系统策略测试 |

未执行的场景不得标记通过；云平台若限制VPN/UDP或后台，应换适合的测试环境。
严格加密DNS政策尚需设备验证，不把使用物理DNS等同于已经满足该政策。

### 草稿验收门槛

1. 确认 `internal/version/VERSION`、平台模板及 Changelog 均为 1.1.7；iOS build number
   来自 `apps/ios/BUILD_NUMBER`，App 与扩展相同；记录干净候选的完整 commit。
2. Windows、Linux、Nix、Android、iOS、fnOS 及统一发布 job 全部成功。
   iOS 使用 Xcode 27.1；不将桌面 Xcode 16.4 构建当作移动端证据。
3. 核对 `release-1.1.7.json`、SHA256SUMS 与下载的每份资产，包含两架构 APK 和
   `fncpn-1.1.7-ios-arm64-unsigned.ipa`。IPA 无签名、描述文件或私钥；两 target 的版本、
   ARM64/device Mach-O、Packet Tunnel 声明与许可证通过结构检查。
4. 对最终 Android APK、重签后的 iOS IPA 覆盖安装，确认身份与配置保留、登录与附加验证、
   LOCAL / DIRECT / RELAY、私网 DNS、Safari/浏览器访问 NAS、断开与恢复、系统 VPN 关闭。
   同签名身份升级与更换团队/标识的行为分开记录。
5. 移动端重点回归：首次菜单、中英文、键盘 Next/Go 与遮挡、横屏表单独立滚动、
   冷启动及退出重开、后台 loading/会话/外部链接、日志文件界面与诊断 ZIP 脱敏。
   Duo 覆盖相机在左/右/下的姿态、折叠/展开、图标直达与展开菜单两种登录返回。
6. 根核心变更覆盖桌面 daemon 正常关闭与连接意图保留；按版本契约执行历史正式版本的
   连接与升级组合。至少明确记录同 MINOR PATCH 领先及拒绝更高 MINOR/不同 MAJOR 的提示。
7. README、官网及中英文安装教程链接可用；旧 latest 不含 IPA 时不得误导为可直接安装。
   公开前记录验收人、设备/系统、候选 commit、产物哈希和最终结论。

草稿可在同版本下替换未公开产物；公开之后不得覆盖。检查完成不会自动创建 tag 或公开。

## 1.1.5 开发阶段基线（2026-10-26）

以下保留 iOS 阶段的验证依据，当前发布编号及产物核验按 1.1.7 执行。

### 开发验证与最终候选

| 项目 | 当时结论 | 后续要求 |
|---|---|---|
| Android 移动端 | 维护者确认本轮开发自测完成；PJZ110 已验证主要登录、网络及交互 | 最终正式签名 APK 覆盖安装、确认连接与数据保留 |
| iPhone | 已使用 DxSign、KravaSign 材料重签，安装及连接验证通过；本轮开发自测完成 | 对最终 unsigned IPA 重签安装，确认 App/扩展均来自同一候选 |
| iPhone Duo | 模拟器折叠/展开、左右侧栏、旋转、菜单与登录返回经维护者确认 | 草稿构建须保留同一实现；不扩大为真实 Duo 硬件验收 |
| iPad | 通用 target 与共享布局可构建 | 实际 iPad/多窗口未覆盖；不承诺多窗口 |
| 自动化 | `check-release.sh` 全套通过，含根模块及移动模块普通/竞态测试、vet、打包、网站与交叉编译；iOS 驱动和资产检查通过 | 提交后的全部必需 jobs 成功，失败不可跳过 |
| 版本与数据 | 统一 1.1.5；无新增 server 要求，远程准入和持久化 schema 不变 | 当前 client 对历史正式 server 的兼容与覆盖升级检查 |
| Release 资产 | 新增未签名 ARM64 IPA、结构校验和构建 manifest | 干净 commit、完整 SHA、同版本/commit 的全部平台资产及 SHA256 |
| 发布操作 | 尚未 commit、push 或 dispatch，等待维护者 review | Review 后才能提交及触发草稿；公开为独立人工步骤 |

本地 Release IPA 已构建并通过结构核验；Android 双架构 Release 编译完成，打包按既有规则
拒绝 dirty 工作区，未生成可发布候选。Nix UI vendor 哈希已随共享源码更新；本机没有 Nix，
完整 Nix derivation 验证仍由提交后的必需 CI 执行。

本地 `--allow-dirty` IPA 只用于 review，其 manifest 不接受为发布候选。开发自测结论
不能代替最终 Release 安装包与完整源码 commit 的对应证明。

### 明确的支持边界

- iOS 15.0 是构建目标，不代表全部 iOS 版本及设备都经真机验收。
- 模拟器应用内 HTTP/DNS 调试不代表系统 VPN、Safari 或其他 App 已经过隧道。
- 无 App Store/TestFlight 分发；未签名 IPA 需要支持 Packet Tunnel 的配套签名材料。
- 证书服务的可用性、设备绑定及撤销由平台与 Apple 决定，项目不保证证书寿命。
- Android 不承诺 Always-on/lockdown、强制停止后的自动恢复或所有厂商省电条件下永久在线。
- 锁屏、蜂窝/Wi-Fi 切换、弱网、多 VPN 和长时间运行按实际设备记录，不外推为所有环境保证。

## 历史发布结论

历史记录作为兼容与技术基线，不证明 1.1.5 的全部场景通过。原始安装包、协议样本及
发布 manifest 按版本留存，历史失败不作为当前版本单独 Changelog 条目。

| 版本 | 已有结论 |
|---|---|
| 1.1.4 | Android ARM64/x86_64 构建、正式证书与资产核验已接入；PJZ110 主要功能、IPv6 直连及中继经过实测。候选与公开状态以对应 GitHub Release 为准。 |
| 1.1.2 | Linux Core/UI 安装与依赖矩阵、正式资产及镜像核验建立基线；NixOS 保持源码/模块安装。 |
| 1.1.1 | fnOS 授权恢复、访问码及 OTP 兼容修复；macOS 安装后启动入口形成正式行为。 |
| 1.1.0 | DNS、客户端恢复与 Windows 网络配置完成相应候选验证；跨网络长期行为仍受实际系统与环境影响。 |
| 1.0.x | 正式协议与数据基线、macOS/fnOS 安装、Homebrew 升级、Windows 安装维护协议及产物哈希核验建立历史依据。 |

### 历史正式产物依据

以下仅保留正式产物核验与边界，详细操作过程不作为当前发布门槛：

| 版本 | 源码 commit | 构建或发布依据 |
|---|---|---|
| 1.0.0 | `478c4e6cb1076071e903c11823a59fa004f364de` | 流水线 37926567426；macOS/fnOS 版本、架构、许可证与 SHA256 通过；未重新安装正式包。 |
| 1.0.1 | `15bed1aaa5ba6532e89d51f86cd2e29148130b6c` | 流水线 37930012922；产物核验、公开及 Homebrew 更新完成；fnOS 重装未覆盖。 |
| 1.0.2 | `0fcb0a89f3a822e55ee17a8bd2d82386faee7b12` | 流水线 37933160822；原始资产复核后公开，不据此声称 NAS 启用已验证。 |
| 1.0.3 | `0b74a7208c8d3436c101af2ef659839e6481c49a` | 流水线 37935906843；runner 真实权限回归与包核验通过，不等同目标 NAS ACL 实测。 |
| 1.0.10 | `ed73f7f83e531c2aa37ec6f963f8e68e4c79602c` | 草稿 38602567019、公开 38605607575；8 个资产与镜像逐项复核。主分支 Checks 38602543466 未记为通过。 |
| 1.1.2 | `c3fd6b2e67243ff1cafde2d2ec3ab5e4c11d210d` | 草稿 39634507085；21 组 Linux 与双架构 Nix 检查，18 个资产核验；Debian 13 ARM64 最终包覆盖安装及兼容验收由用户确认。 |

### 网络恢复验收边界

系统验证覆盖 Wi-Fi/Ethernet 或蜂窝切换、睡眠/锁屏唤醒、NAS 重启、弱网、多网卡与其他 VPN，
观察健康连接保留、恢复及手动暂停意图。macOS 还需检查首次权限弹窗、拒绝/延迟允许、
设置变更及 unsigned/ad-hoc 覆盖安装后的系统身份变化。自动化预算不代表所有环境的实际耗时。

### 1.2.0 Cloudflare 核心收尾（2026-11-22，未公开）

范围为共享 Go 核心、fnOS 管理后台及 macOS 完整入口界面；其他客户端新界面尚未接入。
最终行为见 [Cloudflare 契约](cloudflare-requirements.md)，不把开发期旧测速方案作为验收依据。

- 本轮完整 `scripts/check-release.sh` 已通过：包含全量 Go 测试、竞态与 vet、Fyne 检查、管理页与草稿/进度回归、双架构 Linux
  交叉编译、macOS 13 API 类型检查、版本/本地化及打包结构检查。
- 历史矩阵的 25 个正式 v1.x tag 全部通过，使用原始客户端验证版本识别、注册、配置
  监听、服务重开及撤销；使用历史代码生成身份/配置数据，验证当前升级与原始备份。
- BPF 吞吐计算统一先提升到 64 位再乘，宿主 C 回归直接编译实际算法函数，覆盖正常 TCP
  窗口、32 位边界及改善/回退判定；对象及源码摘要校验进入发布检查。
- 公共入口、NAS 自测、真实链路复用同一 HTTP 引擎；客户端废弃引擎移出生产目录，服务端
  历史固定字节/定时下载/上传会话接口保留以兼容正式旧客户端。
- 推荐应用由 Go 校验报告、网络及原设置，UI 只收集选择与显示确认。网络指纹采用物理链路
  身份；一轮优选也正确记录已优化状态。

以上主机回归不替代最终安装包的 macOS/fnOS 安装升级、真实 WG/长 TCP 热切换、Linux
内核 BPF 加载及网络环境验收。Nix 依赖哈希与完整构建按用户要求留到构建草稿阶段，当前不
声明正式可发布；本阶段目标是核心可继续接入其他客户端。

### 1.2.0 其他客户端入口接入（2026-11-23，本地未提交草稿）

- Windows Win32、Linux Wails、Android/iOS Fyne、HarmonyOS ArkUI 已接入共享入口模式、地址编辑、
  优选进展、推荐应用、最新指标和历史记录；增加 HTTP 裸测试，业务判断仍在 Go。
- 完整 `scripts/check-release.sh` 再次通过，包含历史正式版本矩阵、Go/race/vet、Fyne、
  管理页回归、Linux 双架构核心交叉编译和 macOS 类型检查。新增 Fyne 回归覆盖待选择、
  手动 IPv6、机房/双向指标及旧进度清理；Wails DOM 回归覆盖后端策略渲染和编辑草稿保护。
- Wails Go 独立 module 的间接依赖与校验和已同步，Go 测试及前端测试/build 通过。
- Android 双架构 release APK（本地验证 build 201）、HarmonyOS deviceRelease 未签名 HAP、
  iOS device/simulator Debug 及 macOS ARM64 PKG 构建成功。Windows/Linux 双架构 Go CLI 已交叉编译。
- iOS 本机仅有 Xcode 27.2，正式 IPA 脚本要求 27.1，保留门槛不放宽；本轮目录中的 IPA 是
  27.2 Debug 设备构建重新整理的未签名开发验证包，需自行重签，不属于正式发布产物。
- 本机没有 Windows/MSVC 及 Linux GTK/WebKit 打包环境，因此尚未生成并验证 MSI 和 Linux UI
  安装包；交叉编译的 Windows EXE 是 CLI，不能替代原生 GUI 验收。Nix 构建继续按约定暂缓。
- 包统一放在 `dist/cf-development/20261123-all-clients/`，属于当前未提交源码的本地验证产物，
  不声明同 commit 正式发布或已通过各端设备验收；未部署、未安装到用户设备。

Android 入口设置视觉回归：确认框复用现有设置弹窗的字号、留白与主次按钮；进度区采用独立背景、
可横向滑动的单行阶段和上下行指标，失败详情点按状态文字查看，历史记录按时间/结论/指标分层。
390 像素窄屏和深浅色离屏渲染、Fyne 全量测试/race/vet 通过；双架构 APK 的版本、固定签名、
JNI/ABI 和 16KB 对齐校验通过。新包位于 `dist/cf-development/20261123-android-entry-style/`；
本地验证构建号 202，便于覆盖上一份 201；正式 CI 提交数规则不变。离屏检查不替代设备验收。

移动端入口卡片补充验收：标签与说明 12px/次要色、输入 14px、速度 18px，主操作突出；
单行阶段字体一致，仅用颜色区分激活态。移除未展示初筛候选结果的刷新按钮，保留公共优选主操作。
进度、当前/历史指标及最终选择共用入口卡片，长 IPv6 地址支持横向查看；结果选择保持 Go 推荐与准入。
320px 窄屏、长 IPv6、阶段及深浅色离屏渲染通过，Fyne 全量 race/vet 和 build 204 双 ABI APK 校验通过。
产物为 `dist/cf-development/20261123-android-entry-mobile/`，仍待手机实际安装验收。

移动端选择菜单：入口单选与链路多选统一采用画布边界内的限高滚动菜单，底部空间不足向上展开；
Android 保留标准可见滚动条，长列表定位当前项。40 项网段列表、240px 短屏底部菜单、值回调/关闭和
窄屏渲染回归通过，Fyne 全量 tests/race/vet 与 build 205 双 ABI APK 校验通过。
产物为 `dist/cf-development/20261123-android-dropdown/`，未安装到设备。

移动端整页手势：固定 Fyne 本地 overlay 在超过移动阈值后选择真正的 Draggable，而非被 Touchable
按压反馈截获；该手势后续不派发点击。`scripts/test_fyne_keyboard_tap.py` 在实际移动驱动中验证
按住两秒后慢滑、从按钮/选择框/勾选框/文字起滑、滚动不选择、无容器时移动不点击、正常点按及子控件拖动，
同时保留键盘重排回归。共享 UI race、iOS overlay 结构检查及 build 207 双 ABI APK 校验通过。
产物位于 `dist/cf-development/20261123-android-page-gesture/`，Android 实机体验仍待用户验证。

移动端长页滚动：移除 Fyne 侧边拖动遮罩，Android 使用系统返回；仅 iPhone 安装 UIKit 原生边缘返回，
不再由页面内部拦截边缘纵向滚动。惯性采样最近位置/时间，在绘制动画中按时间衰减，再次触摸或到达边界立即停止，
不再向事件队列异步堆积共享拖动事件；排序/文本/滑块不应用滚动惯性。
测速进展复用标签和卡片，未变化的历史不重建。实际移动驱动的变采样率速度、变帧率距离、
触摸打断与原手势用例通过，UI 控件复用/race/vet、iPhone device Debug 构建、iOS 结构回归和
build 208 双 ABI APK 校验通过。产物为 `dist/cf-development/20261123-android-smooth-scroll/`；
主机自动化不替代手机滚动手感验收。

Android 首页菜单与返回区分：仅首页恢复右划开菜单，纵向拖动直接转交页面滚动，设置/登录不启用该手势区；
回归覆盖首页开菜单、纵向不打开菜单、设置不被返回。惯性减速常数调整为 0.45 秒，尾段最多 2.4 秒，
温和尾段、采样/帧率一致性及触摸打断用例通过。共享 Go 将旧取消记录展示为“已取消，继续使用原入口”，
不展示错误详情、不改历史文件。阶段改成矢量图标+纯文本，几何/文字宽度与渲染检查通过。
UI race/vet、历史展示 race 及 build 209 双 ABI APK 校验通过；产物为
`dist/cf-development/20261123-android-home-and-stages/`，真实手感与手机系统字体仍待用户验证。

### 1.2.0 早期跨端设置验证（2026-11-01，开发历史）

以下记录仅说明当时验证范围；其中早期测速实现已被共享 HTTP 窗口引擎替换，不作为当前候选的验收结论。

- 设置改为各端主窗口框架，移除独立设置网页及旧预览脚本。
- 统一内嵌流式 IPC 测试覆盖取消不停止 Host、带凭据的 loopback IPC 与 Origin 拒绝；测速覆盖结构化 IPv6 不可用、接收计数及 relay 会话断开后重连仍取消旧测量。
- 通过根 module 测试及 client/clienthost/IPC 竞态检查，共享 Fyne 的 `-tags ci` 测试及竞态检查、Wails Go/前端测试和构建；
  已构建 Android arm64-v8a/x86_64 本地验证包、HarmonyOS 未签名设备 HAP 及 iOS 模拟器 App，iOS 真机目标未签名编译通过。
- Windows 原生及 Linux GTK/WebKit 容器仍需在对应系统编译并验收；移动设备的真实 NAS 双链路、
  SSE 连续反馈、前后台切换及关闭页面恢复行为仍需实机验证。上述结果不等同于完整发布验收。


### 移动设置与 IPv6 测速对齐（2026-11-02）

- 移动端默认设置列表、关于/网络链路返回导航、隐藏行内上下箭头、单 packet 中继动画及图标/方向线中心对齐由真实 390px 浏览器预览验证；桌面保留默认通用侧栏。
- 回归覆盖：无连接服务时经本地 HTTP 保存已授权 NAS 的偏好、iOS 共享偏好迁移保留身份及旧副本、未知 schema 不覆盖，以及 IPv6 接口分类为假但目标路由可用时仍进入真实握手。
- iOS 离线共享编辑需要 App 与扩展的 App Group 匹配；未获授权时保留原有连接能力。真机签名与真实 NAS 行为仍需实机验收。

### 设置与测速展示跨端对齐（2026-11-03）

- macOS AppKit、HarmonyOS ArkUI、Linux Wails 和共享 Fyne 采用 daemon 采样时间绘图，移除传输百分比填充；结束后仅保留结果。补齐开关说明、就近提示、Commit 复制和浏览器外链。
- macOS 原生 App、HarmonyOS 应用内隧道 UI 测试包与 iOS 模拟器 App 已在本机编译；Wails 前端构建及自动化检查通过。Windows 原生源码已同步，Windows/MSVC 和 Linux GTK 的本机编译及设备实际联网仍待对应环境验收，不把其他系统上的检查作为替代。

### 2026-11-23 跨客户端测速展示修整

- HTTP 裸测试与 WSS/WG 由共享 Go 核心提供 Cloudflare 中转拓扑；上传确认阶段停止数据流动画。入口选择仅复用有效配置或进行有限 TLS 初筛，不使用 DNS 地址归属判定，不额外运行完整测速。
- Android 阶段栏保持单行横向滚动，滚动条仅移动时出现；网段菜单仍保留可见滚动条。Android 和 macOS 只在测试开始时定位结果，后续刷新保留用户滚动位置。
- 变更仅增加本地运行时展示数据，无远程协议、持久化 schema 或版本准入变更。
- 验证通过：完整 `scripts/check-release.sh`（含历史版本兼容、Go 全量/竞态/静态检查、Fyne 与 Swift 检查），Wails 模块测试及前端测试/构建，AppKit 实际界面预览，Android ARM64/x86_64 build 210 签名与 APK 结构校验，macOS ARM64 完整 PKG 构建。设备端触摸手感与实际网络表现仍待安装验证。

### 2026-11-24 DNS 入口选择与 Android Cloudflare 诊断

- 多端入口菜单及 CLI 增加 DNS 解析，重连重新解析、不扫描官方网段、不测速；沿用已有解析器策略。保留原手动入口与智能历史，DNS 可选文件 schema 1 独立保存并拒绝未知 schema。
- Android/macOS 诊断读取实际入口、模式、WSS 连接和累计收发量，不新增主动探测。支持包白名单保留连接、DNS、测速首字节、HTTP 复用、上下行与 WSS 质量事件和数值；敏感地址、令牌和自由文本仍过滤。
- 全量发布检查通过（历史版本兼容、Go 全量/竞态/静态、Fyne、Swift、前端与跨架构 Go）；另通过 Wails 测试/构建、DNS 无测速与偏好往返/未知 schema 回归、支持包保密校验。Android ARM64/x86_64 build 211 与 macOS ARM64 PKG 已构建，APK 签名与结构校验通过。Windows 原生与 HarmonyOS UI 尚未在目标设备安装验证。
- 用户提供的旧支持包中 1006 条日志没有事件名，不能据此确定 CF 慢的分段根因；已确认最后一次 CF 路径建立及 WG 握手成功，不将其推断为吞吐质量正常。

### 2026-11-25 用户主动建联快速入口准备

- 仅 Connect/Retry 及调度器 workManual 携带前台准备标记；智能入口先复用当前网络缓存，无缓存时对最多 200 个候选进行限时 3 秒初筛，使用已完成成功结果。取消不落入候选应用，不运行上下行测试。
- 本次前台准备产生的待优化标记仅在内存中保存；WSS 存活且连续低流量约 60 秒、流量策略允许时才复用既有后台完整测速和热替换。自动重连、设置页测速、网络链路测试及旧未校准缓存不会仅因缺少时间戳进入新增流程。无持久化 schema、IPC 或远程准入变更。
- 针对性竞态回归通过：200 候选初筛、缓存复用、整体截止后保留成功结果、主动取消、自动准备原流程，以及 WSS 未建立/有业务流量不启动后台测速、空闲后启动。完整 scripts/check-release.sh 通过；Android build 212 ARM64/x86_64 签名与 APK 结构校验、macOS ARM64 完整 PKG 构建完成。实际设备网络耗时仍待安装验证。

### 2026-11-25 Android 同网络入口缓存复用

- Android 提供网络类型/网关原始信息，Go 生成独立稳定入口缓存提示，排除 Network 会话编号、DNS、DHCP 主机地址、临时 IPv6 前缀；实时路由指纹与切网检测保持原有语义。无新增定位权限。无法取得唯一 Wi-Fi 身份时为粗粒度候选缓存，仍执行正常 NAS/WSS/WG 建连验证。
- 旧哈希不可逆，不推断迁移或清空旧记录；升级后首次可能重新筛选一次。
- 通过 Android 快照投影、网关/网络类型隔离、同网 DHCP/IPv6/会话/DNS 变化及实际保存入口命中回归，竞态检查通过。全量发布检查（历史协议兼容、Go 全量/竞态/静态、Fyne、Swift、跨架构构建）完成且无失败；Android ARM64/x86_64 build 213 编译、签名和 APK 结构校验通过。设备端重连/漫游体验仍待安装验证。

### 2026-11-25 Android 入口检测独立于 VPN 服务

- 网络快照、DNS 与物理 socket 绑定迁入应用级 PhysicalNetwork，入口请求不经过 VpnService 启动；已有服务下保留 protect 与物理绑定。停止/撤销中的服务不再被物理网络回调更新 underlying networks。
- Android 入口命令与流式优选先启用仅命令 Host，VPN 服务启动后 Activate 同一 Manager 的连接维护。未包装/削弱可选入口接口，Start/Close 原调用契约保留。实际网络链路测试继续使用原服务启动流程。
- 通过 command-only 不启动 Run、入口 API 可用、关闭闲置核心不激活、核心提升仅启动一次及已关闭核心拒绝激活等竞态回归；完整 scripts/check-release.sh 通过。Android ARM64/x86_64 build 214 编译、签名及 APK 结构校验完成。当前无 ADB 设备，尚未验证真实系统授权弹窗与真实 Wi-Fi/VPN 切换。无远程协议、持久化 schema 或权限新增。

### 2026-11-27 iOS 模拟器公共入口回归

Xcode 27.2 / Device Hub / iOS 27.1，FnCPN iOS Development：设置页进入、拖动滚动、单次确认启动、筛选中取消、完整 200 地址初筛和 6 候选一轮上下行、自动应用、机房与成绩历史展示、DNS 模式切换及恢复自动、终止并重启后设置与成绩恢复均已验证。完整优选选中 173.245.59.160 / SIN，下载 134.91 Mbps、上传 18.64 Mbps；这些数值仅代表当时公共入口网络。原地按住主操作按钮后松开不再被无长按动作的分支吞掉，实际移动端驱动回归含慢拖动取消通过，iOS 构建脚本测试与设备/模拟器构建通过。未申请或启动系统 VPN；模拟器使用应用内核心，不能据此宣称真机 NetworkExtension 生命周期或系统 VPN 路由已验证。

### 2026-11-27 HarmonyOS 7.0 模拟器验证（未通过完整验收）

在 HarmonyOS_Development ARM64 模拟器安装最新 application-tunnel 构建，使用 hdc uitest 操作真实 ArkUI 页面。修复无入口历史时 null.slice 导致设置页崩溃，以及 Builder/ForEach 缓存造成阶段和行指标停留初始状态；复测启动、200 地址筛选、取消、错误详情、DNS 模式切换和重启持久化通过，实时上下行状态可刷新，设备与模拟器构建及 check-harmonyos 通过。

阻塞：六个候选下载可完成，上传首次 1 MiB 请求出现 EOF、连接重置或远端 TLS bad record MAC，未获得完整推荐与应用成功结果。独立最小 Go HAP 使用同一固定 108.162.194.65 访问 speed.cloudflare.com：1 KiB POST 成功，1 MiB POST 失败；TLS 1.2/ChaCha20 和拆分底层 Write 均未消除问题；同样固定目标在 Mac 上 1 MiB POST 返回 200。仅能定位到鸿蒙环境/运行时的大请求路径，尚未证明具体根因，也不能推定真机一定同样失败。临时探针没有保留在生产源码；不得把本次写成鸿蒙完整通过。系统 VPN 仍需真机验证。

#### 鸿蒙上传进一步隔离（2026-11-27）

本机受控接收端验证 1 KiB、64 KiB、1 MiB 的 HTTP/1.1、HTTPS/1.1 与 HTTPS/2 上传均成功，收到的字节数和 SHA-256 完全一致。对同一 Cloudflare 108.162.194.65、同一 Go HTTP/TLS 程序比较：模拟器直接公网连接 1 MiB 失败且无首响应，Mac 透明 TCP 中转成功（TLS 仍端到端由鸿蒙与 CF 完成）。清除模拟器启动环境中的 HTTP/HTTPS/ALL_PROXY 后直连仍失败，不能归因于继承的代理变量。每 1 KiB 写入增加 2 ms 的诊断实验可让 1 MiB 直连成功，但没有将人为限速加入产品。证据支持故障与模拟器直接公网路径和发送节奏有关，尚不能精确区分模拟器 NAT 缓冲/宿主机网络过滤或其他外部因素；不能继续推断 Go TLS/测速请求本身有普遍大块错误，也不能据此推断真机同样失败。

共享测速增加上传连接取得/复用、TLS 版本/密码套件/ALPN、请求写入结果、首响应、请求正文被读取字节数和失败耗时日志，不记录正文、凭据或 TLS 密钥；正文读取量不等同于远端收到量。回归验证保持 Content-Length 与请求重放设置不变。诊断证据保存在本机 `.dev/harmonyos/runtime/upload-investigation/`；临时探针不进入生产源码。

### 鸿蒙入口选择 UI 对齐（2026-11-27）

移除手动入口编辑旁的候选刷新按钮，入口优选统一由触发按钮发起；阶段使用单行横向滚动、固定高度及状态颜色，候选卡片将地址/机房、上下行指标、状态分层显示，未知指标显示占位，详情仅点击状态查看。进度区域位于操作按钮之后、最近记录之前；手动结果复核避免重复展示同一候选列表。鸿蒙模拟器验证无刷新按钮、阶段水平排列、实时下载指标、取消后进度清空；设备/模拟器构建、check-harmonyos 和本地化检查通过。仅调整 UI，不改变共享 Go 筛选和推荐逻辑；公网上传阻塞仍按上文记录。
