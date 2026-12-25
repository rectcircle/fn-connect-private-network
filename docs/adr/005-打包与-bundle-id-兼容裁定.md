# ADR 005：打包与 Bundle ID 兼容裁定（迁移期护栏文档归档）

- **状态**：Accepted
- **日期**：2026-12-25

## 背景

MyGo 客户端定位为旧版 macOS / Windows 客户端（`apps/macos`、Wails 版）的直接替代。迁移期临时文档 `docs/mygo-migration-guardrails.md` 按 Owner 2026-12-25 裁定在提 PR 前删除（过程态不留主干）；其永久裁定沉淀至本 ADR。其余内容已被既有资产覆盖：被否决的新增清单见 ADR-003，反馈机制与 UI 风格见 ADR-001/002，可机器判定的交互标准由 `apps/shared/mygo/AGENTS.md` 与 `invariants_test.go` 护栏单测强制执行。

## 裁定

1. **正式版 Bundle ID 必须沿用 `cn.rectcircle.fncpn`**：MyGo 客户端替代旧版 macOS / Windows 客户端，覆盖升级、配置迁移与 macOS TCC 授权延续均依赖与旧版一致的 Bundle ID，正式打包不得变更。
2. **开发期保留 `cn.rectcircle.fncpn.mygo` 隔离**（`apps/shared/mygo/mygo.json`）：本地开发与验收期间禁止复用生产 Bundle ID，避免与本机生产安装产生 LaunchServices 注册、TCC 权限、窗口状态持久化以及开机自启 plist（`cn.rectcircle.fncpn.ui.autostart`）覆盖冲突。
3. **Phase 2 打包期参数化注入**：打包与发布脚本必须通过构建/打包参数注入 Bundle ID（区分开发态与发布态），严禁在发布路径中硬编码单一 Bundle ID。

## Parity 基线说明（Phase 2 完成前仍有效）

- 迁移期唯一 UI 基线仍是旧版 `apps/macos/FnCPNApp.swift`（只读参考）；交互语义（点击/hover/选中/拖拽/禁用/键盘/反馈/状态联动）须逐控件对齐，凡旧版没有的控件与文案未经 Owner 要求一律禁止新增。
- 该基线在 Phase 2（正式替换旧客户端）完成前持续有效，由 `AGENTS.md` 与 `invariants_test.go` 承载；旧版下线后基线切换为「现有 `apps/shared/mygo` 实现 + `docs/adr/`」。