# 版本管理与客户端/服务端兼容性

本文是项目开发与发布必须遵守的约束，从产品正式版本 **1.0.0** 开始生效。
现有 `0.x` 测试版本不追溯获得本文的兼容性保证；发布 `1.0.0` 前必须完成对应机制与验收。
本文是正式版必须满足的契约；发布流程见 [开发与发布](development.md#github-发布与-homebrew)。

### 1.0.0 数据基线

`1.0.0` 建立正式数据基线，不承诺读取或迁移 `0.x` 开发版本的历史格式、身份与配置。
在 `1.0.0` 准备阶段删除仅服务于 `0.x` 的旧数据迁移、旧路径/服务标识清理、
历史兼容分支及对应测试，不继续维护开发期遗留格式。
仍作为 `1.0.0` 正式格式使用的数据结构不因其源于 `0.x` 而必须删除或重置。

移除历史处理代码不等于安装时自动删除用户数据；不支持的持久化格式应明确报错，
由发布说明给出重置及重新授权步骤，不得静默清空身份、密钥或配置。
正常断开、退出、卸载、故障恢复、临时文件及当前服务残留清理仍须保留。
从 `1.0.0` 开始产生的正式数据遵守本文后续的升级、迁移与回滚契约。

## 1. 统一产品版本

项目采用统一的 `MAJOR.MINOR.PATCH` 产品版本：macOS client、fnOS server、Go CLI
使用同一套发布编号，同一发布的产物来自同一个 Git commit。
根目录 Go module 跟随源码 Git tag，暂不作为第三个产品独立管理版本。

Android、iOS/iPadOS、HarmonyOS 客户端同样使用统一产品编号、同发布同 commit 和本文唯一远程准入规则；
不设移动端例外或独立 server 协议版本。Android versionName 对齐产品版本，versionCode
独立单调递增；HarmonyOS versionCode 从 `apps/harmonyos/BUILD_NUMBER` 读取并独立单调递增；iOS 的 CFBundleVersion 从 `apps/ios/BUILD_NUMBER` 读取并独立单调递增。新增平台仅复用现有能力、不改变协议且不增加 server 要求时允许升 PATCH；
新增 server 要求仍必须升 MINOR。各端发布同编号，编码阶段不等于发布验收通过。

每次正式发布应提供对应版本的 client 与 server 产物；用户可以分别安装、升级两端。
同一次发布使用相同编号，不要求用户安装的两端编号相同。
Git tag 使用 `vMAJOR.MINOR.PATCH`，产品版本只使用纯数字版本，不再创建 RC。
草稿按产品版本和完整 commit SHA 手动构建，不创建版本 tag；草稿用于下载验证，不自动公开。
未公开的草稿可修改 commit、重建、替换资产及重试失败上传；公开的版本及其产物不可覆盖。
公开版本的兼容修复递增 PATCH。公开已有草稿先逐字节复核原始产物，再为该 commit 创建版本 tag 并公开；不重建或上传产物。
macOS 的 `CFBundleShortVersionString`、PKG、CLI、fnOS manifest 和发布文件名使用同一产品版本。
`CFBundleVersion` 使用递增构建号。build number、Git commit 用于构建追溯，不参与远程兼容性判定。
历史 RC 版本字符串仍可识别，仅用于已有版本的诊断，不再作为发布通道。
Homebrew 使用 `fncpn`，只跟随公开版本。

## 2. 唯一的远程版本准入规则

对 `1.0.0` 起的正式发布产物：

```text
允许使用 = client.MAJOR == server.MAJOR
           且 client.MINOR <= server.MINOR

PATCH 不参与兼容性判定。
```

| client | server | 结果 |
| --- | --- | --- |
| 1.2.3 | 1.2.0 | 允许，同 MINOR 时 client PATCH 可以领先 |
| 1.2.0 | 1.4.0 | 允许，server 保持向后兼容 |
| 1.4.0 | 1.2.9 | 拒绝，要求升级 server |
| 1.2.0 | 2.0.0 | 拒绝，要求升级 client |
| 2.0.0 | 1.9.9 | 拒绝，要求升级 server |

“允许使用”保证：在运行环境满足要求、授权有效等正常前提下，客户端在其发布时
已经提供的功能能够在该服务端上正常使用。包括授权与有效会话恢复、设备注册、
配置获取与同步、该客户端已有的连接路径、断线及服务端重启后的恢复、主动断开与清理，
以及设备撤销、权限不足、授权过期等错误处理。

该保证不要求旧 client 获得未来新增功能，也不保证解决网络不可达、上游接口变化等
外部问题。新 server 必须继续接受旧 client 的请求，保留其依赖的字段、语义与行为，
并返回旧 client 能处理的响应。

本项目不要求跨 MAJOR 兼容，不采用逐功能能力协商。client MINOR 高于 server 时，
整个连接被阻止，即使用户暂时不使用新功能，也必须先升级 server。
开发构建、预发布版本和 `0.x` 不自动获得上述正式版保证。

## 3. 版本递增规则

### PATCH：可独立安装的兼容修复

client 或 server 的问题修复、性能改进及打包调整，在不改变兼容契约时升级 PATCH。
必须同时满足：

- 不增加对另一端的新要求。
- 不删除或改变已有协议语义。
- 不要求另一端安装某个 PATCH 才能正常使用。

新增客户端平台若仅复用既有协议和服务端能力，也可按 PATCH 发布。

例如 client `1.2.5` 必须搭配 server `1.2.3` 的设计不允许出现；新增服务端要求应通过
新的 MINOR 表达。安全修复同样遵守版本准入规则，不得暗中增加最低 PATCH 限制。

### MINOR：兼容新增功能

新增功能升级 MINOR。client 依赖 server 新增接口、字段或行为时，必须升级 MINOR，
并发布实现这些要求的对应 server；该 server 仍须支持本 MAJOR 内所有较低或相同
MINOR 的正式 client，不得要求旧 client 同步升级。

纯客户端新增功能若升级 MINOR，同样适用版本准入规则，并应发布对应版本的 server，
即使 server 没有新增协议实现。不得通过例外判断放行较高 MINOR 的 client。

### MAJOR：允许破坏兼容性

删除旧协议、改变已有语义、取消旧 client 支持，或引入不满足既有升级契约的数据与
运行要求时，升级 MAJOR。清理历史兼容实现也必须通过新 MAJOR 完成。
内部重构本身不要求升级 MAJOR；保持外部契约的重构可按实际变化使用 PATCH 或 MINOR。

MAJOR 不同时要求用户升级 MAJOR 较小的一端；不承诺跨 MAJOR 桥接或任意升级顺序。

## 4. 协议实现约束

- server 在固定的 `/version` 入口及 bootstrap 返回 `serverVersion`，HTTP/relay 响应
  保留 `X-FnCPN-Version`，client 请求携带 `X-FnCPN-Client-Version`。最小版本识别入口、版本字段和
  错误表达跨 MAJOR 保持可识别，使旧 client 能准确拒绝新 MAJOR 的 server。
- client 在设备注册与网络配置之前执行版本准入检查；server 重启或连接恢复时重新检查。
  fnOS 网关认证先于应用版本读取；版本请求因 token 失效被拒绝时，先恢复原生会话，
  再重试版本检查。认证流程不依赖 FnCPN 版本通过，认证失败不能被当作版本不兼容，
  会话恢复成功也不能替代版本准入。
- 版本入口返回 404 时，报告 `SERVER_UNAVAILABLE`，提示在 fnOS 安装或启动 FnCPN；
  不将其断言为已卸载。停止自动重连、配置监听和旧网络，保留授权与配置，用户修复后
  手动连接重新检查。普通网络超时或网关 5xx 仍可自动重试。
- 不兼容时停止连接，明确显示两端版本、原因和需要升级哪一端，不得无限重试。
  无法识别版本或收到无效响应时明确报告协议错误，不得默认放行。
- 同一 MAJOR 的新 server 保留旧接口、字段、类型、单位、含义、默认行为及旧 client
  所需的探测和 relay 行为。增加字段不能导致旧 client 失败。
- client 忽略未知响应字段，同时校验必需字段、取值及安全语义。server 可以严格校验
  请求；新 client 所发送的新请求要求必须由对应 MINOR 的 server 支持。
- 远程兼容性使用产品版本判断。本地 IPC 版本和持久化 schema 版本独立管理，
  不与产品版本联动递增，不以本地 IPC 版本替代远程版本准入规则。

## 5. 本地组件及数据升级

App、daemon、privileged daemon 作为安装单元成套升级，不保证任意历史本地组件组合。
安装流程负责处理旧进程退出和新进程启动；检测到组件不匹配时提示完成更新或重启组件。

同一 MAJOR 内，任意较旧正式版直接升级到较新正式版，应保留有效身份、设备关系、
配置和用户连接意图，无须逐个安装中间版本。不得因普通更新无故要求重新授权或注册。
数据迁移应在提交前保留可恢复备份，失败不得留下半迁移状态。

不保证旧程序能读取新程序写入的数据。回滚应恢复升级前程序及配套备份，
旧程序必须拒绝不支持的 schema，避免误读或覆盖。跨 MAJOR 的迁移路径与限制必须
在发布说明中明确，不自动获得同 MAJOR 的直接升级保证。

### 安装维护协议（独立于业务 IPC）

Windows 安装器通过现有 `FnCPN.Client.v1.<session>` 管道使用维护协议 v1。
该入口、4 字节大端长度帧、`maintenanceVersion: 1`、请求 `id` / `method` 与
响应 `maintenanceVersion` / `id` / `ok` / `error` 是固定维护契约；不能随产品版本、
业务 IPC 或数据 schema 递增。响应允许增加字段，必需字段、请求 ID 和成功/失败语义仍须验证。
业务通信将来更换帧格式或端点时，也必须保留此维护入口及其原有帧格式。

- 维护协议仅支持 `identify`（识别维护协议，不返回用户状态）和 `shutdown`（正常退出）。
  先执行现有管道 ACL 和用户/会话/LocalSystem 身份授权；不得绕过授权、配置网络、读取凭据或清空数据。
- 普通业务 IPC 仍要求本地组件配套；维护客户端使用独立的请求/响应结构，不复用业务版本准入。
  业务 IPC 6、7 或更高仍必须接受维护 v1，无须为每次业务升级追加维护版本白名单。
- 保留维护 v1；将来增加维护协议时仍保留这个最小退出入口。旧安装器卸载、回滚等路径也需要它。
- 对引入维护协议前的正式 Windows 1.0.x（IPC 4）及已有 IPC 5 候选，冻结旧退出适配。
  只有收到可识别的旧协议拒绝响应才使用对应的 `shutdown-client-daemon`，不调用业务 `status`。
  未知协议、权限拒绝、损坏响应、忙碌或超时均中止安装；只有明确管道不存在才视为已退出。
- 验证必须覆盖历史 tag 原始 IPC 实现、当前实现及独立改变产品/业务 IPC 版本的构建，
  同时检查正常退出、拒绝退出、身份拒绝和普通业务 IPC 仍拒绝版本不匹配。
  `scripts/windows/test-maintenance-compatibility.ps1` 接入 Windows 检查入口；缺少历史源码时失败，不能静默跳过。

## 6. 发布验收

从 `1.0.0` 起，将本文作为发布门槛：

- 保留历史正式产物、版本信息与协议样本，使用真实历史实现验证兼容性。
- 候选 server 验证同 MAJOR 内所有已发布 client；候选 client 验证同 MAJOR 内
  所有 MINOR 不低于自身的已发布 server，以及当前候选 server。
- 特别覆盖同 MINOR 下 client PATCH 领先 server，以及旧 MINOR client 连接
  新 MINOR server 的组合。仅运行当前源码的测试不能证明历史版本兼容。
- 验证拒绝更高 MINOR client、拒绝不同 MAJOR，以及提示方向准确。
- 验证核心连接流程、重连与历史数据直接升级；兼容性回归应阻止发布。
- 发布说明记录版本、commit、变更类型、升级要求和数据迁移或回滚限制。

远程版本检查、宽容响应解码和独立本地 IPC 版本的实现不能替代正式产物的兼容与实机验收。不得仅修改版本号就宣称满足本文保证。

### 私网探测路径兼容

新版使用 `/api/v1/probe`；`/probe` 在 v1.x.x 中保留相同请求及证明语义，v2.x.x 将废弃。
新客户端仅在版本化路径返回 404 时尝试旧路径，仍验证 HMAC 绑定的服务端版本并执行统一版本准入。

### 1.2.0 正式版的智能入口验证

智能入口使用独立 `cloudflare-smart.json` schema 1，旧入口文件和身份 schema 不变；升级默认仅把旧固定入口保留为手动，新网络历史不覆盖手动设置。新增本地模式字段、智能优化 IPC 和可选 WSS 共享会话控制均成套打包。公开后若客户端新增服务端要求必须升 MINOR，不能用 PATCH 或功能协商绕过唯一远程准入规则。

共享会话验证包含：旧 1.1.0 客户端头与原二进制转发仍可在新服务端使用；新旧 WSS 共享 UDP 源端口，其他客户端端口隔离，交接凭证过期/重放拒绝；新建失败旧通道继续承载数据；客户端热切换保持本地 UDP 和 WG 对端绑定。模式迁移、网络历史隔离、五条记录上限、活跃传输不探测和低流量持续恶化触发优化由本地测试覆盖。实机长期 TCP/SSH 验收仍需使用配套安装包完成，测试不启动 macOS cloudflared。

### 1.2.0 正式版的测速展示与入口编辑

本地 IPC 升为 9，macOS、daemon、privileged daemon 成套安装；Windows 原生 IPC 常量同步，维护协议 v1 不变。新增结构化 `view`/`controls` 仅用于运行时响应，不写入旧 `cloudflare-entry.json` 报告或 `cloudflare-smart.json`；两者仍为 schema 1。新增 `cloudflare-history-metrics.json` schema 1 保存最近五条记录的指标快照，旧程序不读取该独立可选文件。身份、配置、连接意图与旧模式记录不重置；旧记录没有指标时不补造。

远程业务接口及 HMAC 证明语义不变，测速服务端的旧固定字节、定时下载、接收会话接口继续保留。新增后台表单/测试预览接口与同包管理页面配套，不要求远程旧客户端调用。正式发布后不得通过 PATCH 引入新的 server 要求。

验收覆盖：原样读取旧 schema 1 身份/入口/智能记录、未知历史指标 schema 不覆盖、未改变设置不触发应用、手动地址 CIDR 边界、不同本地 IPC 拒绝和维护入口稳定。发布检查枚举仓库内所有符合准入规则的正式 v1.x tag，编译其原始 RemoteClient，验证 bootstrap、注册、配置读取/监听、服务重开后重检、设备撤销和私网配置。历史程序生成的 client/server 数据由候选直接升级，并核对身份、地址、配置、连接意图及原始备份；缺少历史源码或没有正式 tag 时失败。真实安装包、OS WireGuard、休眠/漫游及长期业务连接仍按第 6 节验收，不能用主机 HTTP/数据回归替代。

入口选择使用本地 `entry-selection` 查询与设置（auto/performance/saving/manual），macOS 与 daemon/特权组件配套升级为 IPC 9，Windows 原生常量同步且维护协议仍为 v1。四种 UI 模式在后端投影为既有 `cloudflare-smart.json` 的 smart/manual 与 `cloudflare-cellular.json` schema 1 的 auto/on/off，不把新枚举写进旧严格 schema，保留原有身份、固定 IP、历史与连接意图。流量策略延续客户端全局偏好，手动入口仍按 NAS 保留；旧组合会显示为相应的新模式，读取不重写已有文件。模式切换失败恢复原流量偏好，重复选择不触发应用。保留 `cellular-mode` 本地接口供已有内部调用使用，但设置页不再展示独立开关。该功能不新增远程 server 要求，不改变远程准入或 fnOS 数据格式。回归覆盖旧偏好投影、持久化/未知 schema、切换回滚、自动任务取消及手动优选许可。

推荐应用通过 `prepare-entry-application` 由 daemon 校验最新报告、当前网络、原设置和有效结果，返回是否变化、是否需确认及完整应用请求；`set-cloudflare-entry` 再校验报告时间与原设置，拒绝过期或被替换的结果。UI 不生成地址族、校准来源或重连条件。该改动通过 1.2.0 的同包 IPC 9 提供。网络记忆只使用已有物理链路身份，不以临时 ARP/路由输出标记网络；旧记录保留，不跨网络自动套用。

CLI 入口命令复用 IPC 9 的模式、地址编辑、测量预览、流式优化和应用接口。1.2.0 新增
本地只读 `cloudflare-entry-report`；`EntrySnapshot`/`EntryControls`/`EntryHistoryRow` 为共享
Go 展示类型，导出名称不改变 JSON 契约。不新增远程 server 要求，不修改数据 schema。
CLI 与 daemon 成套更新；取消关闭 IPC 流，不将用户取消作为失败应用，不修改入口偏好。

其他客户端入口界面复用相同 IPC 9 和 Go 展示/预览接口，不增加远程要求或持久化 schema。
Windows、Wails、Fyne、ArkUI 只渲染并提交用户输入；移动端桥接和原生流式传输采用 Go 定义的
操作超时预算，优化、首次连接和长时间测速不受旧短消息超时截断。计费网络状态属于运行时网络
元数据，不改变已有指纹序列化或覆盖正式用户配置。

### DNS 入口选择与 Cloudflare 诊断

1.2.0 新增客户端 `entry-selection` 的 dns 方式，各端菜单与 CLI 同步。DNS 偏好按 NAS 存入独立可选 `cloudflare-dns.json` schema 1；原 smart/manual、cellular schema 不变，身份、固定地址及网络历史不重置。未知 DNS schema 拒绝覆盖。降级成套恢复偏好备份；旧程序忽略 DNS 可选文件，不能假定保留新方式的语义。该方式不新增远程要求。

诊断响应增加可选 connectionDetails，仅包含当前连接状态与读取到的计数，不触发测速或探测。支持包仅保留静态事件名和白名单数值，不导出自由文本、令牌或隧道地址。

所有 Cloudflare 建联触发复用 Go 快速入口准备，不在连接前执行带宽测速。参考机房与粗粒度出口区域仅在运行时短期缓存，待补测意图只在进程内保存，复用已有当前网络 profile；快速筛选结果不标为已完成带宽优选。设置页测速维持原有流程，不新增 IPC、远程接口或持久化字段。

Android 原生快照增加可选 transports/gateways，Go 内部 NetworkSnapshot 增加 EntryIdentity 提示，仅参与入口缓存键，不改变实时 NetworkSnapshot.Fingerprint，也不改变远程协议/IPC/持久化 schema。无该可选提示的平台保留旧行为。旧入口历史保留，旧不可逆缓存键不猜测迁移、不跨记录随意套用。

Android 桥接快照新增可选 transports/gateways，Go 投影为仅运行时 EntryIdentity 缓存提示；不变更远程协议或持久化 schema。运行时 Fingerprint 仍使用原接口/会话/DNS 信息，入口复用指纹单独使用稳定提示。新程序不覆盖旧网络哈希记录；旧哈希无法反推组成，升级后可能首次重新筛选一次。没有可靠 Wi-Fi 标识时该提示可能覆盖配置相同的网络，缓存仅提供候选，连接仍验证真实 NAS/WSS/WG。无新增定位权限。

Android 物理网络访问独立于 VpnService；应用内 Host 可先 StartCommands，服务激活时对同一 Manager 调用 Activate 启动连接维护。既有 Host.Start 行为不变，无远程或持久化契约变更、无新增权限。JNI 桥接方法及版本仍为 1；同包本地组件配套构建。入口优化流不调用 service.ensure，真实网络链路测试维持原服务启动策略。


Android 快照新增可选 dataSubscriptionId，HarmonyOS 快照新增可选 cellular。字段仅用于本地入口缓存键，桥接协议版本与实时网络指纹不变。旧蜂窝缓存键保留，升级后可在新键下重新选择入口。订阅编号仅在本机参与哈希，不写入诊断日志。Windows 自动计费识别读取系统当前联网配置的连接费用属性，不新增持久化字段。

1.2.0 在智能入口 profile 中增加可选 preferredIP，分开保存已完成完整优选的入口与最近成功连接的入口。读取已有记录时，带 optimized 标记的入口仍可优先尝试，首次覆盖前保留原优选入口。降级使用配套备份恢复旧 schema 数据。远程协议和本地 IPC 不变。

1.2.0 默认使用系统 TCP 算法。现有专用算法配置保留，缺少管理员手动加载的当前版本对象时运行采用系统算法。BPF map 仅在本机使用，以对象摘要隔离版本。无需新增服务间 IPC。本地和远程接口、数据 schema 不变。

同包服务端 IPC 9 新增只读 `fn-connect-id`。管理后台改由现有特权服务读取固定的 fnOS
本机端点，保留 bootstrap 的 `nasInfo` 字段和状态语义。读取失败不阻止 bootstrap，
不改变管理端口读取方式、Linux capabilities 或数据 schema。

专用 TCP 算法开机加载由管理员通过 `enable --persist` 显式启用，使用独立的
systemd 加载单元；旧安装保持原有手动加载行为。管理快照添加可选
`cloudflareTCPBootLoad`，状态来自本机单元启用情况，不新增业务 IPC 或数据 schema。
