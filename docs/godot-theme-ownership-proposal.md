# `gx/godot` 根 `Theme` 挂载职责分离与共享缓存统一重绑方案

## 1. 背景与现状

### 1.1 `gx/godot` 的单 `Theme` + `TypeVariation` 架构
`gx/godot` 不会为每个组件或控件单独创建 Godot `Theme` 实例，而是由 `ThemeCache` 维护**全局唯一一个 `Theme.Instance`（`tc.theme`）**：

- 组件内的 `<style> .card { ... } </style>` 在编译期生成唯一 `Class.ID()` 的 `*style.Class`；
- 运行时 `Host.SetClasses` 调用 `ThemeCache.ResolveVariation`，将样式组合编译为 `StyleBoxFlat` / `StyleBoxTexture` 与颜色项，以类型变体（如 `"GX_PanelContainer_1"`）注册到 `tc.theme` 中；
- 具体控件自身不挂 `Theme`（`ctrl.Theme() == Theme.Nil`），仅设置轻量变体名 `ctrl.SetThemeTypeVariation("GX_PanelContainer_1")`，渲染时沿 Godot `ThemeOwner` 指向的根 `Theme` 查找样式。

提交 `b6ebafb` 已通过 `ThemeCache.BeginUpdate()` / `EndUpdate()`（基于 Godot `Object.SetSignalsBlocked(true)` + 单次 `Resource.EmitChanged()`）将一次换肤或挂载期间数百次 `StyleBox` / `Theme` 属性写入合并为 **1 次** `tc.theme` 的 `"changed"` 信号广播。

---

## 2. 解决的结构性问题

1. **`MountApp` 在 `GXUIRoot` 与内部子层重复挂载同一个 `Theme`**：
   - 此前 `MountApp` 在 `GXUIRoot` 设置一次 `SetTheme(th)`，又复用面向外部宿主节点的 `WrapExternalParent` 注册内部子层（`GXContent`、`GXModals`、`GXPopovers`、`GXTooltips`、`GXToasts`、`GXLayer_*`），导致单次 `EmitChanged()` 会对业务子树触发 2 次 `NOTIFICATION_THEME_CHANGED`，且 `Host.SetBaseTheme` 中不得不保留一段反向通过 `GetParent()` 猜测父节点 `Theme` 的补丁代码。
2. **`Theme` 实例替换时的信号屏蔽时序与 `AfterRender` 布局测量时序**：
   - `ThemeCache` 的基础 `StyleBoxFlat` 与各变体 `cv.boxes` 在新旧 `Theme` 之间复用，旧 `Theme` 在 `rebuildTheme()` 期间仍连接在这些 `StyleBox` 的 `"changed"` 信号上，必须保持旧 `Theme` 信号屏蔽直至重绑完成；
   - 同时，`App.Flush()` / `MountApp()` 内部的 `AfterRender`（`EarlyRead` 阶段，如 `TPopover` 测量弹窗高度决定同帧向上翻转）运行在 `rootRef.Flush()` 返回之前——若重绑推迟到 `rootRef.Flush()` 之后，`EarlyRead` 会读到旧主题尺寸。因此 `Host` 实现 `runtime.LayoutFlusher`（`FlushLayout()`），在 `AfterRender` 的 `EarlyRead` 之前提前提交当前 `Host` 持有的脏主题批次与重绑。
3. **跨 `Host` 共享 `ThemeCache`、挂载后 `SetTextures`、重入增删 `App` 及外部 `Control` 复用**：
   - `ThemeCache` 统一登记所有真实挂载根，覆盖多 `App` 共享缓存与公开 API `ThemeCache.SetTextures`；
   - `rebindRoots` 先原地清理失效或已改挂其他 `Theme` 的节点并拷贝**独立快照**，再从快照执行 `SetTheme`，避免 `OnThemeChanged` 同步回调期间挂载新 `App` 或销毁旧 `App` 破坏 `tc.roots`；
   - 重绑时校验目标 `Control.Theme()` 仍属于本 `ThemeCache` 管理的主题 ID，防止外部 `Control` 在 `RootRef.Destroy()` 后改由新 `Host` 复用时被旧 `ThemeCache` 反向覆盖。

---

## 3. 实施方案

### 3.1 `ThemeCache` 统一登记挂载根、快照重入保护与 5 步替换时序（`godot/theme_update.go`）
- **`attachRoot(ctrl)` / `detachRoot(id)`**：以 `Object.ID` 登记真实挂载根，不跨帧持有 Go `Control.Instance` 包装器。
- **`replaceTheme` + `EndUpdate` 5 步执行顺序**：
  1. **保持旧 `Theme` 信号屏蔽**：`replaceTheme(next)` 将旧 `Theme` 及其进入批次前的原始 `SignalsBlocked` 状态推入 `retiredThemes`；
  2. **创建并重建新 `Theme`**：对新 `Theme` 开启 `SetSignalsBlocked(true)` 并完成 `rebuildTheme()` 及同批次修改；
  3. **在最外层 `EndUpdate` 完成新 `Theme` 的 `EmitChanged()`**：排空 `graphics.gd` 异步 void 调用队列，恢复新 `Theme` 信号状态并发出 1 次 `EmitChanged()`；
  4. **通过独立快照统一重绑仍归属本缓存的挂载根**：
     - 阶段一：原地剔除已释放、`IsQueuedForDeletion` 或 `ctrl.Theme()` 已不再属于本缓存（被外部重设或由新 `Host` 接管）的 `Object.ID`，并将存活 ID 拷贝到独立栈快照 `snap`；
     - 阶段二：遍历 `snap`（每次重查 `tc.hasRoot(id)` 与主题归属），执行 `ctrl.SetTheme(theme)`，结束后绝不回写覆盖 `tc.roots`，完整保留回调期间发生的 `attachRoot` / `detachRoot`；
  5. **恢复旧 `Theme` 原有的信号屏蔽状态**：还原 `retiredThemes` 进入批次前的 `SignalsBlocked` 状态。

### 3.2 `Host` 职责拆分与 `LayoutFlusher` 同帧布局同步（`godot/host.go`、`godot/input_router.go`）
- **`Host.FlushLayout()`（实现 `runtime.LayoutFlusher`）**：`MountApp` 与 `App.Flush` 通过 `beginThemeBatch` / `endThemeBatch` 标记 `Host` 持有的帧级批次；当存在 `AfterRender` 钩子且当前批次已产生 `updateDirty` 或 `updateReplaced`（且无调用方显式包裹的更外层 `BeginUpdate` 事务）时，`FlushLayout()` 在 `EarlyRead` 之前立即提交批次并重开干净批次，保证 `EarlyRead` 同帧读到新主题尺寸且总通知次数仍严格为 1。
- **`bindAppRoot(rootCtrl)` / `unbindAppRoot()`**：将 `GXUIRoot` 登记为 `App` 唯一主题根。
- **`wrapAppLayer(layer)`**：内部子层分配 `external: true` 槽位，不登记主题根，不调 `SetTheme`。
- **`WrapExternalParent(parent)`**：外部挂载根分配 `external: true` 槽位，并将 `Control` 登记到 `ThemeCache`。

---

## 4. 边界场景核查

| 场景 | 行为说明 |
|---|---|
| `AfterRender`（`EarlyRead`）与 `TPopover` 同帧翻转 | `Host.FlushLayout()` 在 `EarlyRead` 前完成 `EndUpdate()` 与重绑，`GetThemeFontSize`、`GetCombinedMinimumSize` 与弹窗翻转同帧读取最新主题 |
| `OnThemeChanged` 重入挂载/销毁共享缓存 `App` | 快照遍历保留回调期间新增或移除的 `roots` 注册项，后续换肤持续生效 |
| 外部 `Control` 在 `RootRef.Destroy()` 后由新 `Host` 复用 | `rebindRoots` 校验 `ctrl.Theme()` 归属 ID，自动剔除已被其他 `Host` 接管的外部 `Control` |
| 普通内容层、Portal 层与多独立外部 `Control` | 子层 `Theme()` 为 `Theme.Nil` 继承 `GXUIRoot`；多 `App` 共享缓存、多外部 `Control` 及挂载后 `cache.SetTextures()` 均统一重绑 |
| `CanvasLayer` 等非 `Control` 外部父节点 | Godot `ThemeOwner` 在非 `Control`/`Window` 节点处中断主题继承链，其下控件使用 Godot 默认主题 |
| 离屏挂载（`MountApp(Control.Nil, ...)` / `!IsInsideTree()`） | Godot `Control` 在 `NOTIFICATION_POSTINITIALIZE`（尚未挂入父节点时）会用项目默认主题（如字号 `16`）预填自身的 `theme_*_cache`；离屏状态下 `AddChild` 与 `SetTheme` 虽会更新 `theme_owner`，但因 `!is_inside_tree()` 不会派发 `NOTIFICATION_THEME_CHANGED` 清空该缓存，因此离屏直接读取 `GetThemeFontSize` 仍返回预填缓存值，直至节点挂入 `SceneTree` 触发 `NOTIFICATION_ENTER_TREE` -> `NOTIFICATION_THEME_CHANGED` 后统一刷新为最新主题值 |
