# FnCPN 接口契约

## Android 进程内接口

Android UI 通过 `Call(context, method, params, result)` 复用 client Service 的既有命令和模型，
不开放网络监听器，也不赋予 UI 启停宿主的权限。系统 VpnService 持有宿主，窗口关闭不停止连接。
Java/JNI 系统桥独立使用版本 1：请求 `{version:1,method,params}`，响应
`{version:1,ok,result,error}`。必需版本与成功/失败语义均校验；Java 和 native library 随同一 APK
成套升级，不允许任意方法反射、命令执行或路径访问。桥版本不参与 client/server 远程准入，
也不替代桌面本地 IPC 版本。Android 编码和未验收范围见 [Android 支持](platform-support.md#android)。

## 远程 HTTP / WebSocket

外部统一前缀为 `/app/fncpn`，应用内部路由如下。控制接口只监听应用私有 Unix Socket；私网探测与 DNS 服务另复用 LAN TCP 54790。
网关验证登录并剥离外部伪造的 `X-Trim-*`，注入可信用户身份。已登录用户可以注册设备、读取配置和建立 relay；管理接口仅限管理员。

| 方法 | 路径 | 权限 / 行为 |
| --- | --- | --- |
| GET | `/version` | 已登录；最小 `{ "serverVersion": "…" }`，不依赖网络配置成功 |
| GET | `/api/v1/bootstrap` | 已登录；服务端版本、网络与管理员标记 |
| POST | `/api/v1/devices` | 已登录；按公钥幂等注册并返回配置 |
| GET | `/api/v1/devices/{id}/config` | 已登录；读取设备配置，支持配置长轮询 |
| GET | `/api/v1/devices/{id}/local-probe` | 已登录；取得局域网身份证明所需配置 |
| POST | `/api/v1/admin/dns-test` | 管理员；测试 NAS 侧 IPv4 A 名称解析 |
| GET | `/api/v1/admin/snapshot` | 管理员；管理页完整快照 |
| GET | `/api/v1/admin/devices` | 管理员；设备和实时活性 |
| DELETE | `/api/v1/admin/devices/{id}` | 管理员；仅允许删除实时观测为离线的设备 |
| PUT | `/api/v1/admin/networks` | 管理员；更新网络范围 |
| GET | `/relay/v1/wireguard` | 已登录；升级二进制 WebSocket |

路由与 DTO 的源码依据为 `internal/server/http.go`、`internal/model/model.go`；
配置监听使用 `watch=1` 与 `after=<cursor>`；游标相同时最多等待 25 秒，再返回当前快照。具体响应字段以 `deviceConfiguration` 与 `internal/client/remote.go` 为准。
响应携带 `X-FnCPN-Version` 和 `X-Request-ID`，客户端携带 `X-FnCPN-Client-Version`。
注册、网络配置与重连前检查版本，仅允许 MAJOR 相同且 client MINOR 不大于 server MINOR。
完整约束见 [版本与兼容性](versioning-and-compatibility.md)。
bootstrap 增加可选 `hostname`、`nasInfo` 响应字段。`nasInfo` 包含 `fnId`、`defaultDNSSuffix`、
`fnConnectState`（`ready/not-configured/unavailable`）、`managementScheme`（`http/https`）、
`managementPort`、`managementState`（`ready/unavailable`）。普通 server daemon 通过本机特权 IPC 的
`fn-connect-id` 查询 FN ID。特权服务只读取 `/run/trim-connect.sock` 的 `GET /trimfn`。
管理端口及 `force_https` 仍由普通 server daemon 读取
`/usr/trim/etc/network_gateway_setting.conf`。两项查询均不读取或传输登录凭据。
读取上限为 FN ID 响应 1024 字节、网关配置 4096 字节，HTTP 最长 1 秒，不跟随重定向；
未知配置字段可忽略，必需端口和协议字段仍需校验。两项读取独立降级，失败不阻断 bootstrap，
不清空持久化自定义后缀；页面不从 URL 参数或页面域名推断这些系统信息。

远程响应容忍未知字段，仍校验必需字段、类型和安全语义；请求、本地 IPC、持久化文件保持严格解码。

## 数据面与局域网探测

LOCAL 通过 nonce / HMAC proof 绑定服务端身份与当前版本，不能仅凭 IP 可达就放行。
私网 HTTP 服务默认监听 NAS LAN IP 的 TCP 54790（配置的自定义探测端口同样适用）。

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| POST | `/api/v1/probe` | nonce / HMAC 身份与版本证明，不接受登录 Cookie |
| POST | `/probe` | v1.x.x 客户端兼容入口，语义不变，v2.x.x 将废弃 |
| POST | `/api/v1/dns-query` | 无需额外鉴权的私网 LAN DNS / mDNS 代查 |

新客户端优先版本化探测路径，仅收到 404 时尝试旧路径，仍校验证明及版本准入。
登录、配置、管理和 relay 继续使用 `/app/fncpn/`，私网接口不信任 `X-Trim-*` 身份。
实现见 `internal/server/probe.go` 与 `internal/model/probe.go`。
DIRECT 使用 IPv6 UDP WireGuard 握手判断可用性，网页端口探测不能替代握手。
RELAY 每个 binary message 承载一个 WireGuard datagram；每条连接使用独立 UDP socket，
目标固定为服务端 WireGuard 端口。限制帧、队列和并发；无有效 WireGuard 私钥无法访问内网。
relay 不以 Origin/Host 匹配代替身份认证，剩余资源占用风险见 [Origin 决策](#origin-决策)。

## 局域网域名解析（1.1.0）

### 自动生效与版本

DNS 是连接的内建能力，不设启用开关，不要求单独启动进程或手动填写后缀。
服务端安装/升级后自动准备隔离后缀、LAN DNS 检测和 mDNS 代查；客户端安装/升级后沿用已有授权和连接意图，
在版本准入通过、连接进入 LOCAL/DIRECT/RELAY 后自动应用 DNS。新安装仍需完成首次授权；
已暂停或主动断开的客户端不因升级自动连接。

唯一远程准入规则保持不变：MAJOR 相同且 client MINOR 不大于 server MINOR。
1.0 client 连接 1.1 server 时忽略新增响应字段；1.1 client 连接 1.0 server 时阻止连接并
提示升级 server，不能以关闭 DNS 绕过检查。DNS 运行故障才允许独立降级。

### 名称隔离、自动配置与解析规则

目标是复用 NAS 所在 LAN 已有的 mDNS 和单播 DNS 名称，不要求逐设备配置静态表。
FnCPN 只接管独立后缀，不接管客户端原有 `.local` 或家庭 DNS 后缀。

- `<NAS hostname>.<后缀>` 为内建 NAS 名称，返回已启用家庭网段内的 NAS 本机地址，不依赖家庭 DNS/mDNS。
  NAS 当前 hostname 的便捷入口保留给 NAS，TTL 为 0，仅返回 IPv4 地址。管理页按实际协议和管理端口生成打开链接。
- 默认访问后缀为 `<FN Connect ID>.fncpn`，例如 `myhome.fncpn`；管理员可修改 `dnsSuffix`。
  服务端下发自定义后缀；未设置时客户端依据已有 FN Connect ID 生成默认值。
  已有自定义值升级后保留，无启用开关。
  `.fncpn` 是产品约定的本地 split DNS 命名空间，不声称为 IANA 保留域，查询不发送公共 DNS。
- FN Connect ID 转小写后必须满足 DNS label 约束；不合法时使用 `id-` 加原 ID 的 SHA-256
  前 20 位十六进制作为 label，保证稳定、可复现，不直接拼接任意用户输入。
  用户界面始终展示实际后缀。FN Connect ID 变化时默认后缀随之更新，自定义后缀不自动改变。
- 后缀本身（如 `home-nas.fncpn`）直接解析到 NAS，与 `<NAS hostname>.<后缀>` 一样返回 NAS LAN IPv4 地址。
- `abc.<后缀>` 优先查询 NAS 家庭 DNS；短名称按系统 search domains 展开后再查询裸名称。
  无上游、无记录（NXDOMAIN/NODATA）或上游不可用时，尝试 mDNS `abc.local`。
  不固定来源；普通 DNS 缓存过期后重新按上述顺序查询。同名设备需明确使用 `.local` 入口时不走家庭 DNS。
- `abc.local.<后缀>` 明确查询 NAS LAN 的 mDNS `abc.local`，不向单播 DNS 转发。
  这是访问同名 mDNS 设备的确定入口，不接管本机 `abc.local`。
- `abc.home.lan.<后缀>` 明确查询 NAS LAN DNS 的 `abc.home.lan`，不添加搜索域，
  不回退 mDNS。多 label 输入保留原名，避免擅自修改用户指定名称。
- 例：后缀 `myhome.fncpn` 下，`abc.myhome.fncpn` 自动解析；需要指定来源时使用
  `abc.local.myhome.fncpn` 或 `abc.home.lan.myhome.fncpn`。两端安装/升级并恢复连接后
  自动生效；没有发布名称、没有 DNS 记录的设备不能凭空被发现。
- 单个活动 NAS 安装一套后缀规则。切换 NAS 替换规则并清空缓存。自定义后缀不得与现有
  resolver/NRPT 规则冲突；冲突报告受限，不覆盖其他软件。只对带 FnCPN 后缀的全名生效，
  不修改客户端搜索域，不承诺直接输入裸 `abc`。
- `ServerSettings` 仅增加可选 `dnsSuffix`；上游和搜索域自动读取 NAS 系统配置，
  不提供手动配置项。mDNS 自动在已启用 LAN CIDR 对应接口上运行，不经过 overlay 或 WAN。
- 自动上游优先取有效系统 resolver 的 LAN DNS，并读取 systemd 的真实上游配置；
  无真实 LAN 上游时允许系统明确配置的本机 loopback stub。NAS server 不监听 DNS 53，
  查询去掉 FnCPN 后缀且受总超时限制，不与本机 FnCPN 前端形成递归。真实上游限制在已启用 LAN 范围。
- 后缀及搜索域规范化小写，采用 ASCII LDH label，单 label ≤63、总长 ≤253 字节；
  后缀必须多 label，拒绝路径字符、空 label、IP 字面量、`local`/`localhost` 等特殊后缀。
  查询允许末尾根点；按 label 边界剥离后缀，检查包装后的完整域名长度。

`ClientConfiguration` additive 增加 `dnsSuffix`（空时客户端按 FN ID 生成）、`dnsRevision`；检测到上游、搜索域或
LAN 接口变化时推进配置游标和 revision，客户端失效缓存。旧 client 忽略新增字段。
管理页仅提供后缀设置、NAS 访问链接和名称解析测试；测试显示实际地址及来源。

### 解析请求与 DNS 语义

端口 `54790` 的职责为 NAS 私网 API（Private API），承载身份探测和 DNS 查询。
内部服务名为 `PrivateAPIService`，共享端点配置为 `PrivateAPIConfiguration`；其中
`Endpoints` 供两种能力使用，`Key` 仅供身份探测。DNS 客户端仅接收端点列表。
为兼容已发布 v1 客户端，配置获取 URL `/api/v1/devices/{id}/local-probe`、
JSON `endpoints`/`key` 和原有凭据存储标识不变；这些历史名称不再代表端口仅用于探测。

`POST http://<NAS LAN IP>:54790/api/v1/dns-query` 直接使用私网 HTTP，默认信任内网环境，
不增加请求/响应签名、时间戳、nonce、防重放或登录鉴权，也不依赖设备 ID、设备注册或启用状态。
客户端不携带登录 Cookie 或 Authorization，不读取设备探测密钥；既有 `/probe` 身份证明独立保留。
请求严格解码 `{ "name": "…", "type": "A" }`，最多 4096 字节；name 为去除隔离后缀后的 NAS 侧名称；空字符串表示直接访问后缀本身，返回 NAS 的 LAN IPv4 地址。
成功直接返回 `DNSAnswer`，失败使用普通 HTTP 状态码及统一错误对象。
沿用普通版本头 `X-FnCPN-Client-Version` / `X-FnCPN-Version`，不增加 DNS 专用版本协商。
答案包含 `name`、`type`、`result`、`addresses`、`ttl`、`source`、`revision` 和 `resolvedName`。
result 为 `answer`、`nodata`、`nxdomain`；source 为 `mdns`、`lan-dns` 或内建 NAS 名称的 `nas`。
addresses 最多 32 条；TTL 保留上游剩余值（允许 0，上限 3600），mDNS 当前采用每次实时查询，不保留地址缓存，返回 TTL 0，忽略 goodbye（TTL 0）地址记录；
前端向系统返回的 LAN DNS 正记录 TTL 最多 30 秒，限制系统旧答案的存活时间。
不识别的响应字段可忽略，必需字段和地址安全语义必须验证。

客户端先校验并剥离 FnCPN 后缀；服务端校验去包装名称，再按照上述规则选择解析来源；只接受 IPv4 A 查询，
不接受任意 DNS 报文或调用者指定的上游。单播 DNS 使用明确服务器，不递归调用自身。
CNAME 最多跟随 8 跳并检测环路，每一跳保留包装前的真实名称；最终只返回已启用 LAN/overlay
范围内可用的单播地址，拒绝 loopback、未指定、组播和链路本地地址。
服务端在选定 LAN 接口用临时 UDP 源端口发送 RFC 6762 legacy unicast-response 查询，
以 TTL 255 发往 224.0.0.251:5353；核对响应 ID、名称、发送端口和 LAN 地址，只接受 A 地址记录。
不占用系统已有的 5353 监听器，不在隧道传输或向客户端重播组播。实时查询不维护 mDNS
地址缓存，因此无需依赖长期缓存的 cache-flush；设备退出后后续查询重新判定。
mDNS 无应答仅说明本次未发现，不是权威 NXDOMAIN：便捷入口和显式 mDNS 查询无应答
返回 NODATA、TTL 0，不长时间否定缓存。mDNS 不支持 DNS-SD 服务列表浏览，本期支持名称地址解析。

- 名称不存在返回 NXDOMAIN；名称存在但没有所请求类型返回 NOERROR 空答案（NODATA）。
- 上游超时、无可用上游、无安全可达地址返回 UNAVAILABLE，客户端合成为 SERVFAIL；
  答案地址全部被已启用网段过滤时，附带 `remoteCode: DNS_NO_REACHABLE_ADDRESS`，供管理页显示
  “未找到当前连接可用的地址”，原始错误收进可展开的技术详情；不将其他上游故障伪装成无地址。
  并发资源耗尽返回 RESOURCE_EXHAUSTED，同样映射 SERVFAIL。故障不缓存为不存在。
- NXDOMAIN/NODATA 按上游 SOA 负 TTL 缓存，最多 30 秒；无可用负 TTL 不缓存。
  缓存隔离 NAS 身份、revision、规范化名称与类型；mDNS 未发现不进入否定缓存。
- 客户端对答案再做实际路由校验。DIRECT/RELAY 不返回被本地重叠网段排除的 LAN 地址；
  LOCAL 只返回当前 LAN 可达范围。过滤后没有地址时显示路由冲突或不可达原因，返回 SERVFAIL，
  防止访问到当前网络中的同地址设备。不因名称解析而绕过已有路由冲突策略。
- 本地 DNS 前端支持 UDP/TCP、EDNS 大小约束、TC 截断与 TCP 重试；只接受单 question、
  IN class 的普通查询，拒绝畸形报文及压缩指针循环。不声明 DNSSEC 已验证。
  白名单内未支持的记录类型（含 HTTPS/SVCB、TXT、SRV、PTR）返回 NOERROR 空答案，
  不谎报 NXDOMAIN；不匹配白名单的查询返回 REFUSED。
- HTTP 单次解析总预算 2 秒，上游和 CNAME 链共享预算；客户端合并重复在途查询。
  不设置固定 QPS 限制；保留全局在途 128、本地待处理 128 的并发上限，满时立即失败。
  有限重试不得形成应用查询乘以多层重试的放大。

### 本地应用与生命周期

桌面 DNS 计划独立于隧道网络计划，LOCAL 无须创建隧道或安装远端 LAN 路由。Android 启用系统名称解析时保留 DNS 用 VPN/TUN，不运行 WireGuard，见 [平台差异](platform-support.md#android)。
DIRECT/RELAY 切换不重建相同的 DNS 规则；切换 LOCAL 时按实际 LAN 路由校验答案并失效缓存。
DNS 统一使用上述私网 HTTP 入口，不增加端口，也不依赖 FN Connect 网关、证书或会话刷新。
LOCAL 经物理 LAN；DIRECT/RELAY 经已安装的 WireGuard LAN 路由到同一个 NAS LAN IP。
发送前和返回答案时均检查实际路由；网段冲突、地址不可达时 DNS 独立降级并自动重试，不回退其他入口。
HTTP 不加密，不增加应用层鉴权和防重放；仅复用已有配置中的 NAS LAN 端点。

- macOS：使用 `/etc/resolver/<domain>` 的 `nameserver 127.0.0.1` 和显式 `port`，由 client
  daemon 在 loopback 高位端口提供 UDP/TCP DNS。绑定两种传输成功后才向 privileged-daemon
  提交所选端口；不采用特权 DNS 转发 IPC，不依赖 overlay 地址。
- Windows：使用专用 loopback 地址的 UDP/TCP 53 监听器和 NRPT；自动探测可用 IPv4 loopback IP，端口固定为 53；
  Dnscache 行为仍须完成支持系统实机验收。不使用高位端口（NRPT 不提供此能力）。
  优先复用上次选择的地址，再探测 `127.0.0.153`–`127.0.0.216`；
  每个候选必须同时成功绑定 UDP/TCP 53，失败释放部分绑定，选定后才提交实际地址至 NRPT。
  全部候选冲突、命名空间规则冲突或实际生效策略未指向本产品监听器时报告降级并自动重试，不覆盖已有服务或组策略；策略路径存在时通过系统 `Get-DnsClientNrptPolicy -Effective` 检查实际生效结果。只绑定 loopback，不暴露 LAN/隧道入口。
- privileged-daemon 独立校验后缀、loopback 地址与端口范围，仅安装本产品 DNS 规则。
  同名外部规则冲突不覆盖；产品自有旧规则可按 journal 中的所有权和原内容校验后更新。
  NRPT 使用稳定产品标识，resolver 使用受控文件与所有权记录；不覆盖符号链接。
- 顺序为监听器就绪、提交清理 journal、原子安装规则、发布 DNS 就绪状态；失败回滚 DNS
  子事务，不回滚已成功的数据隧道。daemon 崩溃由组件监督器重启并先清理残留再重装；
  privileged-daemon 用 20 秒租约及每 5 秒清理周期检查 owner 心跳，失联移除规则，避免黑洞。
  客户端在状态变化时更新规则，并每 30 秒兜底检查；每 5 秒通过 `renew-dns` 轻量续约，续约不读取系统规则。
- 改记录、换后缀/上游、切网、切换 NAS、休眠恢复均重新验证并清理相关缓存；Windows 刷新系统 DNS 缓存，macOS 依靠 resolver 配置监视更新；
  系统正记录 TTL 最多 30 秒。断开、暂停、退出、卸载移除自有规则并停止监听；清理前检查内容未被
  外部修改，不删除其他软件资源。升级按现有连接意图自动恢复。
- 状态独立显示 `preparing/ready/degraded` 及结构化原因、当前后缀；管理页仅测试 IPv4 A，显示来源、实际名称和地址。
  失败自动退避重试，最长退避 30 秒，不要求点击启用；IP 访问保持工作。应用自行使用 DoH 或
  绕过系统解析器不在保证范围，HTTPS 证书和访问权限仍由目标服务负责。

## 本地进程通讯协议

### 用户 CLI/UI 与 client daemon

本节区分平台端点与身份校验；后述 JSON 帧规则由桌面 IPC 共用，Android 进程内调用另见本文开头。

- macOS/Linux 使用当前用户私有目录中的 Unix domain socket，父目录权限 `0700`，socket 权限 `0600`。
- Unix 平台从内核读取 peer UID，必须与 daemon UID 一致；Windows 使用 `\\.\pipe\FnCPN.Client.v1.<session>`，校验用户 SID 与会话，另保留受授权的 LocalSystem 维护入口。
- 协议使用 4-byte big-endian 长度前缀加 UTF-8 JSON，单帧最大 256 KiB。
- 每个请求包含协议版本和唯一 ID；响应必须回显 ID。
- 拒绝未知字段、未知方法和超限消息。

### 请求与响应

请求包含 `version`、`id`、`method` 和可选 `params`；响应包含独立 IPC `version`、
`productVersion`、回显 `id`、`ok`，以及 `result` 或结构化 `error`。
常量与编码以 `internal/ipc/protocol.go`、`internal/ipc/codec.go` 为准；
本地组件成套升级，不能用 IPC 版本替代远程产品版本检查。
错误字段和分类见本页的[错误契约](#错误契约)。

### client daemon 与 client privileged-daemon

- 特权端点与用户 IPC 分离：macOS 使用 `/var/run/fncpn-client-privileged.sock`，Linux 使用 `/run/fncpn/<uid>/privileged.sock`，Windows 使用 `\\.\pipe\FnCPN.Service.v1`。
- 方法只允许 `status`、`watch-lifecycle`、`apply`、`remove` 以及
  `get-client-secret`、`put-client-secret`、`delete-client-secret`。DNS 规则通过独立的 `apply-dns`、`renew-dns`、`remove-dns` 管理。
- `apply` 接收完整结构化网络计划，privileged-daemon 独立复验并收敛地址、接口、
  路由和 endpoint；独立 `apply-dns` 计划包含 generation、suffix、address、port，与隧道独立收敛。
  owner 绑定 IPC peer identity，不能由请求冒充其他用户；generation 防止旧进程清理新规则。
- macOS 接受 root 或当前控制台 UID；Linux 接受 root 或实例绑定的 UID；Windows 校验 LocalSystem 或当前活动本地控制台会话的用户身份。
- 任何错误必须保留请求 ID；鉴权发生在解码前时允许空 ID 错误响应。
- 凭据请求仅允许 WireGuard 私钥、fnOS 原生会话、管理页 Web 会话与 Cookie jar
  四种命名空间；用户 UID 取自操作系统
  Unix Socket peer identity，请求不能指定 UID 或路径。FN ID 和凭据类型哈希后生成文件名。此处为 Unix 凭据存取契约，Windows 使用 DPAPI，Android 使用 Keystore 加密存储，见 [平台支持](platform-support.md)。
- root 保存不透明凭据字节，不参与 FN Connect 会话、Cookie 解析或 HTTP/WSS 请求。
- 安装健康检查只依赖 IPC 就绪；自动连接在后台执行，不等待网络或用户授权后才监听 IPC。

### server daemon 与 server privileged-daemon

- 使用 fnOS 应用私有目录中的 Unix domain socket，归属 `root:<app-group>`，权限 `0660`。
- 普通 server daemon 是唯一允许连接该 socket 的非 root 身份。
- fnOS systemd 网络服务使用 `root:fncpn`；socket 创建时即为 `0660`，崩溃重启后仍保留应用属组，不依赖启动脚本事后修复。
- 方法只允许 `status`、`apply` 和 `remove`。
- `apply` 携带完整期望状态，不发送增量系统命令或版本号。
- privileged-daemon 独立校验 overlay、peer 地址、监听端口、转发网段和防火墙规则。
- 服务端私钥只由 privileged-daemon 生成和读取；普通 server daemon 只获得服务端公钥。
- HTTP/WSS 请求及其 Header、Cookie 和原始 body 不得透传到 privileged-daemon。

### 局域网权限等待

本地用户 IPC `continue-remote` 释放 daemon 当前的局域网权限等待，不启用 AutoConnect，
不注册设备，也不改变远程版本准入。状态响应可选字段 `localNetworkAccess` 表示
原生连接观察结果，`localNetworkWaiting` 表示是否正在等待用户处理权限。
`recheck-network` 只提交自动健康检测，遵守暂停与退出登录意图；本地组件成套升级。

### 1.1 DNS 数据升级

server state schema 1 → 2，client config schema 2 → 3；本地 IPC 版本为 5，两端原生界面同步更新。
读取旧正式 schema 并验证后，先保留 `state.schema-1.backup.json` / `config.json.schema-2.backup`，
再以原子写入提交新 schema。保留设备、网络、身份凭据和 autoConnect；DNS 设置缺省自动生效。
旧程序拒绝新 schema；回滚需恢复旧程序及对应备份，不自动清空或重新授权。

## 链路设置与测速（1.2.0）

macOS 原生 App 与 CLI 共用 daemon 的链路策略。local 固定第一且始终启用；远程链路默认为
`ipv6`、`fn-connect`，允许排序和禁用。设置按本机及 FN ID 保存在配置旁的 `.links`
（独立 schema 1），缺少文件使用默认顺序，不改写身份配置；未知 schema 不覆盖。

| IPC 方法 | 行为 |
| --- | --- |
| `link-settings` | 返回 `{fnId, links:[{link, enabled}]}`，local 不可编辑 |
| `set-link-settings` | 提交同结构，必须且仅包含两条远程链路；FN ID 变更时拒绝 |
| `speedtest` | `{link:"ipv6"\|"fn-connect"\|"all"}`，一次请求输出连续进度帧，最后一帧 `active:false` |

测速没有独立任务 ID、状态查询、取消接口或持久化任务。流式 IPC 仅用于新 `speedtest` 方法，
沿用原有长度帧、请求 ID、产品与业务 IPC 验证；普通请求和维护协议仍返回单帧。
关闭调用连接取消测试 I/O，daemon 用独立且有界的清理上下文恢复正常选路。
App 关闭设置窗口会取消该调用；CLI Ctrl-C 同理。重新测试先取消当前调用，再发起新调用。
连接操作仍由既有 operation 锁串行执行，用户主动断开/更换连接意图会使旧连接 generation 失效，
测试不得复活旧意图。没有全 NAS 测速占用锁，不同设备可同时测试。

测速全部访问现有 NAS IP 的私网 HTTP API（默认 TCP 54790），不新增端口、overlay listener
或网关测速入口。认证网关的 private API 配置响应增加可忽略的 `speedTestKey`，独立于探测密钥，
每次调用获取且不写入旧探测缓存；旧 probe、DNS、网关和 relay 接口保持原行为。

| 私网接口 | 行为 |
| --- | --- |
| `GET /api/v1/speedtest/latency` | WebSocket 升级后使用 RFC 6455 Ping/Pong，排除建联耗时 |
| `GET /api/v1/speedtest/download` | 普通 HTTP 二进制下载，客户端计量接收字节与耗时 |
| `POST /api/v1/speedtest/upload` | 普通 HTTP 上传，同请求响应体以 SSE 返回接收统计 |

三个接口均校验 `X-FnCPN-Client-Version`，请求另带 `X-FnCPN-Device`、`X-FnCPN-Time`
（Unix 秒，±30 秒）及 `X-FnCPN-Proof`。证明为 `speedTestKey` 对 UTF-8 字符串
`fncpn-speedtest-v2\n{deviceId}\n{method}\n{path}\n{timestamp}` 的 HMAC-SHA256，编码为无填充
base64url。证明绑定设备、方法及路径，并且只接受来自该启用设备 WireGuard 源地址的请求；
没有服务端 token、nonce 注册表或跨请求会话。短时间内同一设备可重新发起同一接口，不产生占用。
不接受 Cookie，不允许客户端代理或 HTTP 重定向绕过指定 NAS。

当前 1.2 客户端复用 `WindowThroughput`：下载连续 HTTP 字节流，上传两个并发普通
有限长度 POST，按接收确认计量；优先 HTTP/2，普通 HTTP/1 保活回退，不依赖同请求双工
SSE。`chunkBytes` 表示有限请求长度，服务端读完并返回接收字节数。客户端先预热，再采样
十秒，停止派发后等待在途请求完成；尾部计入统计，不能为了凑十秒取消有效请求。
完整窗口、块大小和超时见 [测速口径](development.md#候选筛选与测量口径)。

已发布旧客户端使用的无 `chunkBytes` 上传 SSE、定时下载和上传会话接口继续保留原语义；
不以当前客户端不再调用为理由删除远程兼容接口。历史回归使用原始正式 tag 的实现。

测速先走现有真实建联、WireGuard 握手及 NAS 身份验证，强制所选链路且禁止回退。
本机没有公网 IPv6 时前置跳过 IPv6，其他所选链路继续。对同 LAN 测试，仅向配置已授权的 NAS
IP 增加临时 /32 隧道路由，绑定 WireGuard 源地址，结束后恢复正常路由与选路。
已完成单项实时呈现，整轮结束后才展示结果表；失败仅属于本轮结果，新测试和关闭提示不会被历史错误反复覆盖。


### 各端设置与统一测速入口

设置页与主窗口使用相同框架：macOS AppKit、Windows Win32、Linux Wails、
Android/iOS/iPadOS Fyne、HarmonyOS ArkUI。移动端首页为“网络链路 / 关于”，系统返回与原生导航一致；
桌面默认通用。设置不使用独立网页或嵌套 WebView，NAS 管理页面不受此变更影响。

所有平台的链路偏好统一使用开关：左侧拖动手柄、中间名称、右侧开关。开启/关闭分别表示启用/禁用；关闭保留原优先级位置。局域网行布局一致、整体淡化，开关始终开启且不可操作，也不可拖动。连接按从上到下的顺序尝试已启用的链路。测速链路选择仍使用多选勾选框，不与启用开关混用。

偏好、链路发现、建联、验证、测量、错误分类、取消与恢复由 Go daemon 负责。
UI 仅提交选择并呈现 `SpeedTestStatus`。CLI `link speedtest --link ipv6|fn-connect` 与 `--all --json`
使用同一 `Service.HandleStream`；本地组件 IPC 9 成套安装，远程协议和持久化 schema 不变。
CLI 默认使用纯文本：每个链路完成后立即输出一行结果，整轮结束后输出文本汇总；显式 `--json` 才输出 NDJSON 进度。

`SpeedTestResult.outcome` 为 pending/running/success/unavailable/failed/canceled；
`reason` 为稳定原因码，`message` 用于展示。no_local_ipv6/no_server_ipv6/server_disabled
是 unavailable，不设置 error；实际握手或测量故障为 failed。整体 outcome 单独描述结果，
`stage=completed` 仅表示流程（包括恢复）已结束。单项完成立即更新结果。

内嵌 daemon 提供与 socket IPC 等价的 `Host.Stream`，Android 直接调用。
HarmonyOS/iOS 的单响应系统消息桥通过 `native-transport` 获得随机 loopback 地址与 256 位 Bearer 凭据，
以 `/ipc` POST 发送标准 IPC Request，接收标准 Response NDJSON。它只是通用 IPC 传输适配，
无设置专用 API、页面、Cookie、CORS、任务注册、状态查询或轮询；拒绝 Origin、代理和跳转。
凭据仅经已有本地系统桥返回，随 Host 生命周期失效。关闭流取消请求，恢复使用 daemon 的独立预算。

测速本体仍访问 NAS IP 上现有私网 API：WebSocket Ping/Pong 延迟不包含建联，
下载和上传复用共享 HTTP 窗口引擎；总预算与 HTTP 超时由核心控制。
测速期间观察网络健康和 relay 会话 epoch，短暂断开后重连也会终止旧请求，报告 relay_interrupted。
移动端动画只插值视觉，不推算测速结果；上传/下载多个点沿整条路径通过中继。
IPv6 直接复用正常发现、目标路由检测与握手，不以本机公网地址分类排除，也不回退其他链路。

iOS 的离线链路偏好使用主 App 和扩展共同授权的 `group.<主 App bundle ID>` App Group；只共享
`links.json`（独立 schema 1）与 `current-nas.json`（独立 schema 1），不迁移或共享身份、密钥、Cookie 或连接意图。
首次启用时复制并保留原 `.links` 文件；共享配置用文件锁及原子写入协调 UI/扩展，未知 schema 拒绝覆盖。
既有签名未包含 App Group 时保留原 provider-local 偏好及连接能力，离线共享编辑需要重新配置匹配的签名授权。

测速状态的 `sampleElapsedMs` 表示扣除预热后的实际采样时间（上传直接来自 NAS 接收统计），
`targetSampleMs` 表示目标采样窗口。两者不表示传输完成百分比；上传只有收到 NAS 的有效
complete 响应才产生最终上传结果。既有 `progress` 保留采样预算比例语义，不能用于断言完成。
各端设置折线按 daemon 采样时间绘制，超过窗口后滚动；下方仅显示中性时间轴基线。
这些是向本地状态增加字段，不新增 server 接口或远程版本要求。

### 入口推荐应用

`prepare-entry-application` 输入 `{fnId, ip, testedAt}`，只标识最新报告的一条记录；返回
`{changed, confirm, title, message, request}`。daemon 校验当前 NAS、物理网络快照、结果
时效、完整上下行和原设置，并生成地址族、校准来源及时间。前端只展示结果/确认，再将
`request` 原样交给 `set-cloudflare-entry`；应用端重新检查 `expectedReportAt` 和
`expectedSettings`。不变的选择不探测、不重写数据、不重连。

`cloudflare-entry-report` 只读取当前 NAS 的最近本地报告，不建隧道、不访问 NAS 登录接口、不
应用结果；返回与流式优选相同的 `EntrySnapshot`（`view`/`controls`）。CLI 通过它在后续进程
中查看结果、选择入口，再使用上述预览/应用流程；不能直接写配置或自行认定结果可应用。

## 错误契约

`internal/model.Error` 在 HTTP、IPC、授权结果、状态快照和诊断输出中使用相同字段：

| 字段 | 含义 |
| --- | --- |
| `code` | 稳定分类，决定客户端是否要求登录、暂停或重试 |
| `message` | 简短原因，不以 `internal error` 替代已知业务错误 |
| `retryable` | 是否可以自动重试；不能只根据 HTTP 状态猜测 |
| `operation` | 最具体的失败阶段，例如 `relay.handshake ...`、`ipc.apply`、`configuration.load` |
| `detail` | 脱敏后的底层原因，包括主操作及回滚失败；不是原始响应转储 |
| `httpStatus` | 实际 HTTP/WSS Upgrade 状态；没有 HTTP 交互时省略 |
| `remoteCode` | 外部服务业务码，例如 FN Connect `5000`、`3000037` |
| `requestId` | 错误源的请求 ID，用于跨日志定位 |
| `clientVersion` / `serverVersion` | 版本准入错误中的两端产品版本 |
| `upgradeTarget` / `releaseURL` | 需要升级的一端及对应发布下载入口 |

Go 的 `Cause` 保留本地 `errors.Is/As` 错误链，不序列化。跨进程由 `detail`
传递可安全显示的原因，GUI、管理页和 CLI 不再只显示 `message`。
`diagnose.errors` 列出本次诊断中同时出现的特权、物理网络和配置读取问题，
不因为已有 `status.lastError` 而丢弃其他诊断失败。

示例：

```json
{
  "code": "PERMISSION_DENIED",
  "message": "remote request returned HTTP 403 Forbidden",
  "retryable": false,
  "operation": "relay.handshake wss://example.fnos.net/app/fncpn/relay/v1/wireguard",
  "detail": "forbidden origin; failed to WebSocket dial: expected handshake response status code 101 but got 403",
  "httpStatus": 403,
  "requestId": "example-request"
}
```

## 分类

| 错误码 | 典型场景 | 常见 HTTP 映射 | CLI 退出码 |
| --- | --- | --- | --- |
| `INVALID_ARGUMENT` | 参数、网络计划或请求体非法 | 400 | 2 |
| `AUTH_REQUIRED` | 缺少或失效的网关会话 | 401 | 3 |
| `PERMISSION_DENIED` | 管理员/控制台 UID 权限不足、网关 403、系统权限失败 | 403 | 6 |
| `NOT_FOUND` | 资源不存在 | 404 | 7 |
| `ALREADY_EXISTS` | 资源冲突 | 409 | 5 |
| `FAILED_PRECONDITION` | 本地配置损坏、状态或前置条件不满足 | 412 | 8 |
| `DEVICE_REVOKED` | 设备删除或禁用 | 410 | 7 |
| `UNAVAILABLE` | DNS/TCP/TLS 连接失败、服务未就绪、502/503、中继断线 | 503 | 4 |
| `CONFLICT` | 并发状态冲突 | 409 | 5 |
| `TIMEOUT` | context/网络超时、握手超时、授权过期 | 504 | 124 |
| `CANCELED` | 用户取消或父 context 终止 | 499 | 130 |
| `INTERNAL` | 无法归入已知类别的内部故障 | 500 | 1 |
| `PROTOCOL_ERROR` | 非法 JSON、IPC 协议/响应 ID 错误、错误的 WSS Upgrade、探测证明不匹配 | 400 | 8 |
| `RESOURCE_EXHAUSTED` | 中继连接容量、HTTP 429、磁盘/文件描述符耗尽 | 429 | 4 |
| `DISCOVERY_FAILED` | FN Connect 返回非零业务码 | 外部响应可能仍为 200 | 4 |
| `SERVER_UNAVAILABLE` | 版本入口返回 404，提示安装或启动 FnCPN，停止自动恢复 | 保留实际 404 | 1 |
| `VERSION_INCOMPATIBLE` | 远程版本准入失败，提示升级指定一端 | 本地准入判定；保留实际响应状态 | 8 |

外部响应中的 HTTP 状态保留原值。已知结构化错误保持它自己的分类；
无结构化错误时，401 映射登录失效，403 映射权限拒绝，不能把二者混为一谈。
fnOS 网关也会以 HTTP 200、纯文本 `invalid token` 拒绝缺失或无效的登录会话。
API 与 WSS 统一将这一完整响应识别为 `AUTH_REQUIRED`，保留真实 HTTP 200 和
网关原因，提示重新授权；不将它误报为 JSON 解码失败。只匹配这条已确认的响应，
其他坏 JSON、包含相似文本的页面、读取失败或超限响应仍按协议错误处理。
一般 5xx 可重试；容量 429 可重试；本机磁盘/文件描述符耗尽不可盲目自动重试。
FN Connect 非零业务码不伪装为内部程序错误，也不在未知语义下自动重试。

### 应用停用与自动恢复

fnOS 停用应用时，网关可能撤下 `/app/fncpn/` 路由，返回非 FnCPN 错误结构的
HTTP 404，而不只是 502/503。将它归为不可重试的 `NOT_FOUND` 会使 WSS 重拨退出、
客户端清理隧道并停留在 ERROR；之后启用应用也不会自动恢复。

版本入口 `/app/fncpn/version` 的 404 是明确例外：返回 `SERVER_UNAVAILABLE` 并停止自动重连、配置监听和旧网络，保留身份与配置，用户安装或启动服务端后手动连接重新检查。不能据此断言应用已卸载，规则见 [版本契约](versioning-and-compatibility.md)。

对其余请求路径位于 `/app/fncpn/` 下、且响应未携带可识别 FnCPN 错误结构的
404，统一按 `UNAVAILABLE`、`retryable=true` 处理。HTTP 配置/长轮询与 WSS
共用此规则；真实 HTTP 404、请求阶段、请求 ID 和安全原因仍保留，使用既有退避重试。
空正文、HTML 和未知 JSON 也适用，但正文继续遵守脱敏与大小限制。

其他路径的 404 保持 `NOT_FOUND`；FnCPN 明确返回的结构化错误优先，
不把设备不存在、设备撤销或权限拒绝改成临时停服。401、403、410 和
HTTP 200 `invalid token` 的分类也不变。此规则表示客户端可重试，
不保证服务端会恢复：应用一直停用时仍无法通信，用户可主动断开。

## Origin 决策

仅 `/relay/v1/wireguard` 不校验 Origin，包含 WebSocket 库的默认 Origin 限制。
原生客户端可以自行填写 Origin，且 FN Connect 可能改写 Host，二者相等不能用作
原生客户端认证。这个接口只搬运 WireGuard 密文：网关认证会话，WireGuard 认证
设备并保护明文。仍保留登录校验、二进制报文、报文大小、连接数和队列限制。

剩余风险是恶意网页可能借已有浏览器登录态占用中继资源；它没有设备私钥时不能
获得隧道权限。这个决定不取消管理 HTTP API 的管理员检查，也不开放 root IPC。
