# FnCPN MyGo 工程护栏（常驻）

> 本文件仅沉淀长期有效的工程不变量与框架暗坑；所有用户可见文档与新增 ADR 一律使用中文撰写（保留必要技术名词、命令与代码标识符）。

## 1. MyGo 框架暗坑（必读）

- **`p.Line` 仅支持轴对齐线段**：斜线会被渲染成 detached 水平短线残影（如测速示意图箭头）。画折线/曲线用 `p.StrokePolyline`，不要用 `p.Line` 画斜线。
- **WebView 首跳 303 白屏**：`Untrusted: true` 窗口在文档提交前 `origin == ""`，默认导航守卫会拦截 303 同源重定向导致永久白屏。必须先以 `URL: ""` 创建窗口并注册 `win.Page().OnWillNavigate` 放行同源导航，再调用 `win.Page().LoadURL(...)`。
- **异步 `ui.Effect` 防误清空**：程序化渲染信号（如快照回填）结束后 `ui.Effect` 会异步触发；必须记录最近一次程序渲染值（`rendered*`）或可编辑态守卫，避免异步回调反写并清空只读/已填字段。
- **系统右键菜单国际化**：须匿名引入 `github.com/egoist/mygo/locales/zh-Hans`，并在 `MYGO_LOCALE` 未显式设置时将 `FNCPN_LANG` 同步到 `MYGO_LOCALE`。
- **遮挡窗口丢帧（`held_frames`）**：macOS 设置窗口被完全遮挡时可能积压旧帧，复用 `window_flush_darwin.go` 的 `FlushOccludedFrame` 机制处理。
- **i18n 工作流**：所有用户可见字符串必须走 `a.trFn` / `a.tr` / `a.trPeek`，词条统一维护在 `localization/messages.json`（同步至 `apps/shared/mygo/resources/en.json`），修改后必须执行 `python3 scripts/sync-localizations.py` 并以 `--check` 校验。

## 2. 产品 UI 与范围底线

- **主窗零外层滚动条**：主窗体（560×620）禁止包裹外层 `ui.ScrollView()`；诊断区双分支高度——摘要态固定 `Height(84)`（约 4 行），展开「诊断详情」态用 Flex `s.Grow(1)` 弹性吃满主窗剩余纵向空间；两种状态均在原区域内原地替换、内部可滚、文本 `.Selectable()`，主窗始终零外层滚动条。
- **反馈机制白名单**：仅允许**阶段/内联弱化状态标签 + 系统弹窗（AlertDialog / NSAlert 等价物）+ 系统通知**；**禁止**窗内 toast 浮层或成功绿色横幅。
- **视图层零 Emoji**：界面图标一律使用 `icons.go` 内矢量 SVG，禁止在视图字符串中使用 Emoji。
- **范围克制**：以现有 `apps/shared/mygo` 实现与 `docs/adr/` 为基线，**禁止**超出任务 spec 自作主张新增未要求的按钮、交互、文案或流程。

## 3. 自动化门槛

改动 `apps/shared/mygo` 后必跑：`go build -o /dev/null .`、`go vet ./...`、`go test -race -count=1 ./...`（含 `invariants_test.go`）、`CGO_ENABLED=0 go build -o /dev/null .`、`GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o /dev/null .`。

---

迁移期 parity 规则与 Bundle ID 兼容裁定见 `docs/adr/005-打包与-bundle-id-兼容裁定.md`（临时护栏文档已归档至 ADR）。
