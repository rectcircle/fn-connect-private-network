# 故障排查与使用限制

本文面向安装、登录和连接失败时的自查。错误字段见[接口文档](interfaces.md#错误契约)。

## 先检查这些条件

- NAS 已启用 FN Connect，FnCPN 应用已安装并在应用中心运行；先确认通过 FN Connect 能正常访问 fnOS。
- fnOS 安装包要求系统版本不低于 `1.1.3100`；选择与 NAS 架构一致的 x86_64 或 ARM64 FPK。
- Mac 需要 macOS 13 或更新版本，安装包区分 Apple Silicon 和 Intel。
- Windows 需要 Windows 10 22H2（build 19045）或更新的 ARM64/x64 系统，不支持 32 位或 Windows Server。缺少 WebView2 Runtime 时首次安装需要联网。Windows 10 和原生 x64 已由用户完成验收。
- 安装客户端、启动特权服务和修改系统网络需要管理员授权；安装 NAS 应用和修改服务端网络设置需要 fnOS 管理员。普通 fnOS 用户可以登录和连接，但不能管理服务端。
- NAS 需要内核 WireGuard、netlink、nftables 及相应特权服务正常工作。FnCPN 不要求预装 `wg`、`ip` 或 `nft` 命令；缺少命令本身不代表缺少运行能力。

## 登录失败：两步验证、访问码与会话

从 1.1.1 起，macOS、Windows 客户端和 Go CLI 的原生登录支持 **FN Connect 访问码**与 **fnOS 两步验证（OTP）**。输入 FN Connect ID 后会探测访问码要求；图形客户端在有需要时显示访问码字段。提交账号密码后，若需要两步验证，进入独立 OTP 步骤，只显示 OTP 和“信任此设备”，可用“上一步”返回修改账号密码。管理后台使用独立 Web 登录会话，并复用访问码网关会话。

- 提示 `ACCESS_CODE_REQUIRED` / "该 NAS 开启了访问码"：FN Connect 网关拦截了未验证的请求，输入访问码后重试。忘记访问码时，管理员可在 NAS SSH 中执行 `/usr/trim/bin/security_service --access-code` 查看。
- 提示 `ACCESS_CODE_INVALID`：重新填写访问码后重试，已填写的用户名和密码会保留。
- 提示 `ACCESS_CODE_RATE_LIMITED`（HTTP 429）：网关已临时封禁尝试，等待后重试，不要连续提交。
- 提示 `TWO_FACTOR_REQUIRED` / `TWO_FACTOR_CODE_INVALID`：输入当前有效的六位 TOTP 码；勾选“信任此设备”后，fnOS 可能在后续登录中跳过该设备的 OTP，具体由 NAS 的信任策略决定。
- 提示 `TWO_FACTOR_SETUP_REQUIRED`：该账号强制两步验证但尚未绑定密钥，需先在 fnOS 网页端完成绑定，客户端不会代为绑定。
- 提示密码错误：核对 FN ID、用户名和密码，确认使用的是目标 NAS 的 fnOS 账号。
- 提示登录过期、`AUTH_REQUIRED`、401 或 `invalid token`：在客户端重新登录。密码不会持久化保存；长期会话失效后需要再次输入。访问码验证结果以 `os-access-code` 会话 cookie 保存，重连时自动重放，无需重复输入。
- 提示 403 / `PERMISSION_DENIED`：检查当前操作是否需要管理员，以及网关或访问策略是否拒绝请求；403 不一定表示密码错误。
- 提示发现失败、429 或超时：检查 FN Connect、DNS 和网络出口，避免连续点击重试触发上游限流。

如果在 fnOS 关闭 OTP 后仍停留在原 OTP 页面，点击“上一步”重新提交账号密码，让客户端获取新的认证结果。关闭或取消勾选“信任此设备”不会撤销 fnOS 已保存的设备信任。

需要重新触发 OTP 验证时，可执行 `fncpn logout` 后重新登录：这会清除原生登录、访问码及管理后台会话，保留 NAS 配置与隧道设备身份，并在下次登录生成新的 fnOS 登录设备标识。

支持范围及后续能力见 [产品需求](product.md)。

## 服务端端口与防火墙

端口必须按实际使用路径放行，包括 NAS 防火墙、路由器 IPv6 防火墙、VLAN/访客网络隔离，以及客户端所在网络的出站策略。下表为默认值；修改过端口时以 fnOS 设置、FnCPN 管理页及发现结果为准。

| 端口 / 通信 | 用途 | 放行范围与要求 |
| --- | --- | --- |
| NAS `54789/UDP` | WireGuard 数据通道；公网 IPv6 DIRECT 直连 | 需要直连时，允许客户端到 NAS 该 UDP 端口及返回流量；尤其检查路由器和 NAS 的 IPv6 入站规则。管理页修改监听端口后，同步修改规则 |
| NAS `54790/TCP` | LOCAL 局域网身份探测及三种连接路径的 无需额外鉴权的 DNS 查询，仅监听 NAS 私网 IPv4 地址 | 允许物理 LAN 和 WireGuard 客户端访问该 NAS LAN IP；跨 VLAN 时检查 ACL。无需向公网开放或做公网端口映射 |
| NAS fnOS Web 入口，默认 HTTP `5666/TCP` / HTTPS `5667/TCP` | NAS 网页及已连接客户端的配置监听、管理 API、认证 WebSocket | 按实际启用端口放行；LOCAL 通过 LAN、DIRECT/RELAY 通过已安装隧道路由访问，无需额外向公网映射 |
| FN Connect HTTPS/WSS 入口，通常 `443/TCP` | 发现、登录、控制接口和 RELAY 中继 | 客户端及 NAS 需能正常使用 FN Connect；客户端网络允许访问实际返回的入口，代理或网关需支持 WebSocket Upgrade 和长连接 |
| NAS 到 LAN 目标设备的实际服务端口 | 访问共享、网页等内网服务 | NAS 转发策略、目标设备防火墙及服务监听地址均需允许访问；FnCPN 连通不代表目标服务端口自动开放 |

FnCPN 的控制、管理与 WSS 接口只监听应用私有 Unix Socket，通过 fnOS 网关的 `/app/fncpn/` 路径提供服务，**没有需要额外映射到公网的独立 FnCPN HTTP TCP 端口**。fnOS 的 HTTP 管理端口默认是 `5666/TCP`；其本地 `/app/fncpn/` 入口提供同一应用 API，并仍由 fnOS token 鉴权。

客户端读取并缓存发现响应中的 `port.httpPort` / `port.httpsPort`，已连接后优先经 NAS
本地 Web 入口进行配置监听、版本检查、会话恢复及后台访问；无端口提示或直达网络不可用
时回退 FN Connect。初始接入、发现及 RELAY 数据通道仍可能依赖 FN Connect。选路规则见
[架构设计](architecture.md#控制请求选路)，日志判断见[会话恢复与控制选路日志](architecture.md#会话恢复与控制选路日志)。

使用 FN Connect 中继通常无需在家用路由器上新增 IPv4 入站端口映射；公网 IPv6 直连则要求对应 UDP 入站可达。不要把上表理解为所有端口都要对公网开放，也不要通过关闭整个防火墙来排障。

检查顺序：

1. 在 fnOS 应用中心确认 FnCPN 已启动，管理页网络状态正常，没有端口占用或网段冲突。
2. 在 NAS、路由器及中间网络检查实际协议和端口：TCP 放行不能替代 UDP 放行，IPv4 规则也不能替代 IPv6 规则。
3. 同一局域网却未进入 LOCAL 时，检查 TCP 54790、FN Connect 网关、访客网络/AP 隔离及跨 VLAN 策略。
4. 网页能打开但 DIRECT 失败时，检查双方 IPv6 和 UDP，而非仅测试网页端口。TCP 端口测试或 ping 成功不能证明 WireGuard 握手成功。
5. RELAY 失败时，检查 HTTPS/WSS 出站和代理策略；WSS 建立后仍需完成 WireGuard 握手，才能判断隧道成功。

## Cloudflare 隧道：避免系统代理干扰

NAS 或客户端启用系统代理、透明代理时，可能出现 Cloudflare 隧道准备失败、TLS 握手超时，或普通网页可访问但隧道无法建立。将以下域名及其子域名加入代理的**直连／排除列表**：

| 域名后缀 | 用途与示例 |
| --- | --- |
| `cftunnel.com` | 隧道握手与连通性检查，包括 `h2.cftunnel.com`、`quic.cftunnel.com`、`probe.cftunnel.com` |
| `argotunnel.com` | 隧道入口发现及功能探测，包括 `region1.v2.argotunnel.com`、`region2.v2.argotunnel.com` |
| `trycloudflare.com` | 创建 Quick Tunnel 的 `api.trycloudflare.com`，以及客户端访问的动态隧道地址 |

同时检查以下出站端口：

- NAS → Cloudflare：HTTP/2 使用 **TCP 7844**，QUIC 使用 **UDP 7844**；按端口配置代理排除时，将相应端口设为直连。
- NAS 创建 Quick Tunnel、客户端访问动态隧道地址：使用 **TCP 443**，按上表域名设为直连。

如果代理具有域名嗅探或目标地址改写功能，也应排除上述域名，避免把已选择的入口 IP 改写为握手域名。**嗅探排除不等于直连分流**，两项都需要核对；不必将所有 HTTPS 流量或整个 `cloudflare.com` 域名设为直连。

保存并应用代理设置后，在 FnCPN 重新连接或重新测试。先确认 NAS 隧道状态为“已就绪”，再确认客户端 WireGuard 握手及 NAS 私网访问成功。上述均为出站连接，无需在路由器做公网端口映射，也不要关闭 TLS 证书校验。

域名与端口依据：[Cloudflare Tunnel 网络要求](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/tunnel-with-firewall/)、[Quick Tunnel 配置](https://github.com/cloudflare/cloudflared/blob/2026.10.4/cmd/cloudflared/tunnel/cmd.go)。

## 已连接但无法访问 NAS 或 LAN

- **只有中继，没有直连**：DIRECT 要求 NAS 有可用公网 IPv6，且客户端网络支持 IPv6；不满足或握手失败时会回退中继。RELAY 是正常连接路径，速度受上游和网络条件影响。
- **访问地址不对**：LOCAL 使用 NAS 局域网地址；远程连接优先使用连接详情中的 NAS 私有地址。默认是 `10.253.203.1`，管理员改过网段后以详情为准。
- **网段或端口冲突**：默认 overlay 为 `10.253.203.0/24`，WireGuard 为 UDP 54789。服务端发现冲突不会自动随机切换；由管理员在管理页修改并同步防火墙规则。
- **本地与远端 LAN 网段重叠**：客户端会提示冲突并保留 NAS 私有地址访问。若需访问远端同网段设备，应调整网络规划；反复重连不会消除地址歧义。
- **NAS 可达，其他 LAN 设备不可达**：确认目标网段已在服务端启用，NAS 自身能访问目标设备，目标服务已监听正确地址。再检查 IPv4 转发、宿主机防火墙、Docker 的 FORWARD/DOCKER-USER 规则和目标设备防火墙。NAS 本机可达不等于转发路径已放行，详见 [LAN 转发与 Docker](#lan-转发与-docker)。
- **其他 VPN 或安全软件冲突**：检查是否接管相同路由、DNS 后缀或拦截特权服务。可暂时断开其他 VPN 做对照，按冲突范围调整配置。
- **主动断开后不自动连接**：断开会保留暂停意图，重启或切换网络也不会取消暂停；需要再次点击连接。

## IP 可用，但域名不可用

支持局域网域名解析的版本通过 FnCPN 专用后缀访问远端设备，使用界面显示的完整名称，例如 `abc.myhome.fncpn`。裸 `abc` 或原来的 `abc.local` 仍由客户端本地网络解析；设备没有 LAN DNS 记录或发布 mDNS 名称时，FnCPN 也不能凭空发现它。

- 确认客户端能通过当前路径访问 NAS LAN IP 的 TCP 54790；DIRECT/RELAY 依赖已安装的 LAN 路由，网段冲突时 DNS 降级，不回退网关。
- 在服务端管理页测试 LAN DNS/mDNS；确认 NAS 能访问上游 DNS、目标设备位于已启用的 LAN 网段。
- 使用 LAN DNS 时允许 NAS 到实际上游的 UDP/TCP 53；使用 mDNS 时允许 NAS 与目标 LAN 的 UDP 5353 组播，网络隔离可能阻断它。无需把这些端口映射到公网，NAS 上 FnCPN 也不额外监听 DNS 53。
- macOS 依赖本机 loopback DNS 和系统 resolver；Windows 依赖 loopback UDP/TCP 53 和 NRPT；
  Linux 依赖 systemd-resolved stub 与自有 DNS 接口。端口或规则冲突可能只使 DNS 降级，IP 访问仍可用。
- 浏览器自带 DoH、其他 VPN 或自定义解析器可能绕过系统规则。检查对应应用的解析设置，并与系统解析结果对照。

解析语义和平台约束见 [接口契约](interfaces.md#局域网域名解析110)。

## Linux：系统托盘 / 顶栏没有 FnCPN 图标

FnCPN 的 Linux 托盘使用 AppIndicator / StatusNotifierItem。GNOME 需要相应 Shell 扩展才能在
顶栏显示图标；仅安装应用的 Ayatana 运行库不会为 GNOME 添加托盘宿主。没有图标本身不表示
Core 连接失败。其他桌面请先确认面板已启用兼容的托盘组件，无需安装 GNOME 扩展。

### GNOME：安装托盘扩展

在对应发行版执行以下一组命令：

```bash
# Debian / Ubuntu
sudo apt update
sudo apt install gnome-shell-extension-appindicator

# Fedora
sudo dnf install gnome-shell-extension-appindicator

# Arch Linux：完整更新系统，避免部分升级
sudo pacman -Syu gnome-shell-extension-appindicator
```

包信息可核对 [Fedora 官方包页面](https://packages.fedoraproject.org/pkgs/gnome-shell-extension-appindicator/gnome-shell-extension-appindicator/)
和 [Arch 官方包页面](https://archlinux.org/packages/extra/any/gnome-shell-extension-appindicator/)。
openSUSE 等系统若官方仓库没有提供适配当前 GNOME 的包，可从
[GNOME Extensions 的 AppIndicator and KStatusNotifierItem Support 页面](https://extensions.gnome.org/extension/615/appindicator-support/)
按网站提示安装与当前 GNOME Shell 兼容的版本。

### 注销、重新登录，再以普通用户启用

安装后保存工作，**注销桌面并重新登录**，让 GNOME 加载新扩展；仅关闭 FnCPN 或重新打开终端
可能不够。在重新登录后的 GNOME 桌面终端执行，**不要使用 sudo**：

```bash
# 查找此系统实际安装的扩展 UUID
gnome-extensions list | grep -Ei 'appindicator|statusnotifier'
```

不同发行版使用的 UUID 可能不同，以前一条命令输出为准。常见启用命令如下，选择对应一条：

```bash
# Debian / Ubuntu
gnome-extensions enable ubuntu-appindicators@ubuntu.com

# Fedora / Arch
gnome-extensions enable appindicatorsupport@rgcjonas.gmail.com

# 确认已启用
gnome-extensions list --enabled
```

也可以在 GNOME 的“扩展”应用中打开 AppIndicator 扩展及扩展总开关。随后重新打开 FnCPN：

```bash
fncpn-ui
```

如果提示扩展不存在，先确认已经注销并重新登录，再核对 `gnome-extensions list` 中的 UUID，
不要反复用另一个发行版的 UUID 启用。如果扩展已列出但图标仍不出现，使用
`gnome-extensions info <实际UUID>` 检查状态及兼容性，并确认扩展总开关未关闭。

FnCPN 关闭主窗口后会隐藏到托盘；托盘尚未可用时，可再次执行 `fncpn-ui` 找回窗口，
不必重新安装 Core 或删除连接配置。“退出”会等待用户 Core 服务停止并清理连接，
保留配置和自动连接意图；停止失败时 UI 保留并在诊断中报错。
托盘“打开”会传递桌面激活令牌/菜单时间戳请求前台显示；Wayland 的最终焦点由桌面策略决定。

## 安装、证书与版本问题

- **macOS 拦截安装或启动**：当前包未做 Developer ID 签名和公证；按 [安装说明](../README.md#mac手动安装) 处理可信来源的安装包。移除下载隔离标记不会授予局域网权限；系统询问局域网访问时也需允许。
- **Windows 提示未知发布者**：当前 EXE/MSI 未签名。确认下载来源、架构及管理员授权；安装或界面失败时检查 WebView2 Runtime 是否可用。
- **本地 IPC / 特权服务不可用**：用完整安装包修复或覆盖安装，使 GUI、CLI 和后台服务成套更新；仅替换一个可执行文件可能造成不匹配。
- **TLS / 证书失败**：检查系统时间、域名、DNS、网络代理及证书有效期。FnCPN 使用系统信任和限定域名的内置官方根证书；不要以关闭证书校验作为解决办法。外部浏览器采用自己的信任设置。
- **版本不兼容**：正式版仅在 MAJOR 相同且 client MINOR 不大于 server MINOR 时允许连接，PATCH 差异不阻止连接。client MINOR 更高时升级 server；MAJOR 不同时升级 MAJOR 较小的一端。以界面诊断中的下载链接为准，详见 [版本与兼容性](versioning-and-compatibility.md)。
- **旧数据格式不受支持**：`1.0.0` 不承诺迁移 `0.x` 开发期数据。先备份并核对错误及发布说明，不要直接删除配置、身份或密钥；正式版降级按配套备份恢复。

## LAN 转发与 Docker

能访问 NAS 的 overlay 和 LAN 地址，只证明到本机的 INPUT 路径可用，不能证明
FORWARD 路径可用。若 NAS 自身能访问 LAN 设备、`ip_forward=1`、客户端路由正确，
但客户端无法访问该设备，应同时检查 FnCPN 和宿主机其他 base chain。

nftables 中一个 base chain 的 ACCEPT 不是最终放行，后续同 hook 的链仍可 DROP。
2026-10-02 实机记录中，FnCPN 的优先级 `-10` 链先放行，随后 Docker 的 `ip filter / FORWARD`
默认 DROP 丢弃了四个 ICMP 请求；数据包未到 POSTROUTING，已有 masquerade 不能补救。

修复仅针对已有的 iptables-nft `DOCKER-USER` 扩展链增加带所有权注释的窄范围规则。
不修改 FORWARD 策略、不清空 Docker 链、不关闭 Docker，也不绕过位于这些规则前的
管理员 DROP。相关读取、同步和清理失败继续经特权 IPC 及服务端日志报告；停止和
卸载时只清理 journal 对应的规则。其他防火墙布局不自动改写。

原理和扩展点参考：
- [nftables base-chain priority 与 verdict 语义](https://wiki.nftables.org/wiki-nftables/index.php/Configuring_chains#Base_chain_priority)
- [Docker 宿主机接口转发规则](https://docs.docker.com/engine/network/firewall-iptables/#allow-forwarding-between-host-interfaces)

## 导出诊断与日志

在客户端的诊断或日志页面选择「导出诊断与日志」，保存支持包。HarmonyOS 也可在日志页使用「打开目录」查找导出的日志副本。需要检查 NAS 或桌面后台的原始日志时，可查阅 [各平台日志位置](#日志位置)。

### 日志位置

| 进程 | 路径 |
| --- | --- |
| macOS 用户 daemon | `~/Library/Logs/FnCPN/client.log` |
| macOS root daemon | `/var/log/fncpn/client-privileged.log` |
| Windows 用户 daemon | `%LOCALAPPDATA%\FnCPN\Logs\client.log` |
| Windows 系统服务 | `%ProgramData%\FnCPN\Service\Logs\service.log` |
| Linux 用户 / 特权服务 | 见 [Linux 数据与日志路径](development.md#linux-构建与部署) |
| fnOS server daemon | `/var/apps/fncpn/var/logs/server/server.log` |
| fnOS root daemon | `/var/apps/fncpn/var/logs/privileged/privileged.log` |

fnOS 生命周期失败也写 stderr 和应用中心的临时错误文件，不跨属主写业务日志。
日志轮转上限 10 MiB，保留 5 份。macOS 安装阶段脚本输出由系统安装器收集。

#### HarmonyOS 日志与导出

应用私有 `logs/client.log` 记录共享客户端事件，`logs/privileged.log` 记录平台调用事件，
最多各保留两代轮转备份；日志页只列实际存在且非空的文件。预览/复制限制最近64KiB，
默认滚到末尾，异步剪贴板完成后显示 Toast。完整脱敏诊断 ZIP 复用共享 `internal/support`，
包含 support.json、snapshot.json、README.txt 和存在的日志；不会把 ZIP 挤入256KiB IPC帧。

“打开目录”将完整日志复制到系统 DOWNLOAD 返回的目录（通常为 `Download/cn.rectcircle.fncpn/`）
内的 `fncpn-logs-<时间戳>` 子目录，再拉起华为文件管理应用；它是日志副本，不暴露私有身份或凭据。
文件管理器对目录提示的支持取决于系统，拉起失败保留导出并提示位置。

云真机可从平台导出 HiLog；本地连接设备可用官方 `hdc -t <target> shell hilog -x`。
筛选 `FnCPNStartup`（页面/窗口初始化）、`FnCPNUI`、`FnCPNAdmin`（独立后台会话检查）和
`FnCPNNetwork`（DNS、protect、VPN建立/清理）标签。系统业务错误保留 code/message，
避免 `[object Object]`。底层技术细节保留原文用于排障，用户操作提示提供中英翻译。

### 提交问题前

保留发生时间、客户端和服务端版本、操作系统与架构、连接路径（局域网直达、IPv6 直连、FN Connect 中继或 Cloudflare 隧道）、完整错误详情，以及“NAS 能否访问、LAN IP 能否访问、是否只有域名失败”等现象。安装了 CLI 时可运行：

```bash
fncpn version
fncpn status
fncpn diagnose --json
```

结合 [诊断指南中的日志位置](#日志位置) 检查对应时段。分享前检查并脱敏 FN ID、用户名、内外网地址等个人信息；不要提供密码、Cookie、token、私钥或完整凭据文件。runtime 崩溃日志可能包含未脱敏内容，应单独检查后再分享。
