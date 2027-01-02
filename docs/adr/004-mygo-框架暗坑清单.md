# ADR 004：MyGo 框架暗坑台账（Append-only）

- **状态**：Accepted
- **日期**：2026-12-23

> 本台账采用追加式维护，记录 `mygo v1.0.0-beta.13` 在本仓库实测踩到的底层暗坑，每条均包含现象、根因、修法与复现条件。

## 坑 1：遮挡窗口积压旧帧（`stale-frame` / `held_frames`）

- **现象**：macOS 设置窗口被其他窗口完全遮挡时，后台异步 `c.Post()` 推送的状态更新（如测速完成或链路排序保存结果）不会刷新像素和无障碍树，切回前界面停留在旧帧。
- **根因**：`mygo` 中 `ui.windowHost.holds()` 在 `!inputDue && !e.inFrame && occluded()` 时返回 `true`，异步 `c.Post()` 不置 `inputDue`，导致帧被无限期挂起，直到收到 `SurfaceShown` 或输入事件。
- **修法**：通过 `apps/shared/mygo/window_flush_darwin.go` 的 `flushOccludedWindowFrame` 在遮挡态向 `MyGoSurfaceView` 发送无害的 `mouseExited:nil`（触发 `PointerLeave` 置 `inputDue = true`），在不抢焦点、不改 z-order 的前提下放行挂起帧。
- **复现条件**：macOS 下打开设置窗口并被其他应用完全遮挡，随后触发异步 IPC 状态回写。

## 坑 2：隔离 WebView 首跳 HTTP 303 白屏（`Untrusted` 导航守卫）

- **现象**：主窗点击「管理后台」打开隔离 WebView 后永久白屏。
- **根因**：`AdminProxy` 对带票据的初始本地回环请求（`/app/fncpn?fncpn_proxy=<token>`）写 Cookie 后返回 HTTP 303 重定向至 `/app/fncpn`。在 `mygo` darwin 后端中，`LoadURL` 的一次性 `programmatic` 标记在首跳被消费；303 未提交文档导致 `w.origin == ""`，WebKit 跟随 303 时默认 `Untrusted` 守卫判断 `pageOrigin(nav.URL) == ""` 为 `false`，直接取消重定向。
- **修法**：在 `apps/shared/mygo/admin.go` 中以 `URL: ""` 创建 `Untrusted: true` + `NewEphemeralSession()` 窗口，先注册 `win.Page().OnWillNavigate` 允许同源导航（含 303 重定向与初始 `about:blank`）并拦截跨源，再调用 `win.Page().LoadURL(parsed.String())`。
- **复现条件**：任意以 `Untrusted: true` 打开且首跳返回 3xx 重定向的 WebView 页面。

## 坑 3：系统右键菜单与运行期 Locale 不同步

- **现象**：中文界面下选中诊断区文本并右键，菜单仍显示英文 `Copy` / `Select All`；环境变量仅设 `FNCPN_LANG` 时 `mygo` 内置本地化不生效。
- **根因**：`mygo` 默认仅内嵌英文翻译表，需显式匿名引入 `github.com/egoist/mygo/locales/zh-Hans`；且 `mygo` 读取 `MYGO_LOCALE` 而非 `FNCPN_LANG`。
- **修法**：在 `apps/shared/mygo/main.go` 匿名导入 `locales/zh-Hans`，并在 `MYGO_LOCALE` 未设置时同步 `FNCPN_LANG` 至 `MYGO_LOCALE`，随后调用 `mygo.App.SetLanguages("zh-Hans", "en")`。
- **复现条件**：中文环境启动 MyGo 应用并对 `.Selectable()` 文本弹出右键菜单。

## 坑 4：`ui.Painter.Line` 仅支持轴对齐线段

- **现象**：链路测速示意图中节点左右两侧出现不明蓝色 5px 横短线（`r4b-1`）。
- **根因**：`mygo` 的 `p.Line(x1, y1, x2, y2, ...)` 底层按轴对齐矩形绘制，传入斜线箭头坐标（`segB-5, laneY±4 -> segB, laneY`）会被拍扁成脱离主线的水平小短线。
- **修法**：删除斜线 `p.Line` 箭头调用（`apps/shared/mygo/components.go` 抽出 `speedTestLinkSegments` 仅输出水平通道线段）；确需绘制斜线/折线时必须使用 `p.StrokePolyline`。
- **复现条件**：在 `ui.Box().Draw` 中调用 `p.Line` 绘制 `x1 != x2 && y1 != y2` 的斜线。
