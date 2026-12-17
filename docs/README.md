# 文档索引

文档按主题维护，以源码及明确的产品契约为依据。修改行为时更新对应主题，不再追加一份与现有设计并行的阶段方案。

| 文档 | 内容 |
| --- | --- |
| [产品需求](product.md) | 用户流程、P0 范围、角色、状态、验收条件和后续能力 |
| [技术架构](architecture.md) | 进程边界、WireGuard、网络恢复、存储、事务与安全决策 |
| [项目布局](project-layout.md) | 源码归属、依赖与迁移门槛；各客户端源码已迁入 apps/，共享应用按 Fyne/Wails 组织；平台验收单独记录 |
| [接口契约](interfaces.md) | FnCPN HTTP/WSS、本地 IPC 与局域网探测 |
| [fnOS 协议参考](fnos-protocols.md) | 本机信息、本地 Web / FN Connect 路由、Cookie、原生登录与保持登录、访问码及 OTP |
| [故障排查](troubleshooting.md) | 系统要求、登录限制、端口与防火墙、连接及域名问题自查、Linux 系统托盘扩展安装 |
| [开发、构建与发布](development.md) | 环境、各端开发构建、测试、签名、GitHub 发布、Homebrew、夸克镜像与官网部署 |
| [版本与兼容性](versioning-and-compatibility.md) | 从 1.0.0 生效的版本、协议、数据升级和发布约束 |
| [平台支持与技术决策](platform-support.md) | macOS、Windows、Linux、NixOS、Android、iOS 与 HarmonyOS 的支持范围、方案结论、决策依据和验收边界 |
| [MyGo 迁移方案（草稿）](mygo-migration-plan.md) | MyGo 1.0 框架调研、逐端支持度与硬约束评估、2～3 套 UI 收敛方案及分阶段 PoC/迁移计划 |

Cloudflare 工程参考见 [入口与测速](development.md#cloudflare-入口与测速开发)和 [TCP 算法](cloudflare-tcp-algorithm.md)。

用户安装和使用从 [项目 README](../README.md) 开始；变更记录见 [CHANGELOG](../CHANGELOG.md)。

需求与实现不能替代验证结果。历史 PoC 参数和旧版实测只在证据文档中有效，不作为安装说明；未完成场景及明确暂缓的范围如实记录。上游未公开协议按研究时间记录，不宣称稳定支持。
