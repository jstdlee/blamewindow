# blamewindow → Go + MyGo 重写：决策简报

> 事实来源：`work/ref-blamewindow/main.py`（687 行）、`README.md`、`mygo@v1.0.0-beta.19` 源码、`work/ref-gpu-hud-mygo`（同工作区 mygo 原生 UI 参考实现）。
> 只做分析，未改任何代码。

---

## 1. Target

**目标用户**：SRE / 运维 / 后端开发，一台机器上同时挂着 3–10 个 RDP / SSH / Windows Terminal / PuTTY 窗口，其中混着生产与测试。

**核心 JTBD**
- 「在我敲命令之前，让我 1 秒内看出哪个窗口是生产。」
- 「这个标记要黏在窗口上：切走、切回、被别的窗口盖住，它都还在。」
- 「我关掉工具之后，别给我留下任何痕迹。」

**成功指标（可测）**

| 指标 | 现状 | 目标 |
|---|---|---|
| 冷启动 → 完成一次标记 | 需点 3 次 + 2 个模态框（L335 取色框、L340 Toplevel） | < 10 s，键盘可达 |
| 重启后标记恢复 | 0（无持久化） | 100%（按 exe/类名匹配） |
| 退出后目标窗口外观还原 | 不可靠（见 P0-1） | 100%，有 `--selftest` 验证 |
| 被标记窗口的额外 CPU | 每窗口 60 fps 定时器（L530）+ z 序操作 | 单 ticker，< 1% |
| 静默失败 | 存在（Win10 上 DWM 无声失效） | 0，全部错误类型化并可见 |

**为什么值得重写（不是修修补补）**
1. tkinter 到不了 Apple 观感：无 Vibrancy / 圆角 / 系统字体 / 暗色模式 / 动效，也无法跟随 Windows 主题。
2. 结构性问题：`refresh_windows` 每 10 秒整树重建（L247–266 + L675–678）、每窗口 16 ms 轮询（L530）、`original_style` 单字段（L419）——这些是数据模型问题，不是局部 bug。
3. 分发：README 要用户自己 `pyinstaller --onefile`；Go 单二进制无运行时。
4. MyGo beta.19 已经把我们需要的能力全部铺好（见 §4），重写的边际成本低于继续在 tkinter 上做视觉与架构改造。

---

## 2. 当前不足（全部带源码事实）

### P0 —— 错误结果 / 状态泄漏

| # | 问题 | 证据 |
|---|---|---|
| P0-1 | **`original_style` 是实例级单字段，Reset 会恢复错窗口。** 每次 Blame 都覆盖同一个属性；Reset 任何窗口都用「最后一个被 Blame 的窗口」的 style 写回。 | L419–420 赋值 `self.original_style` / `self.original_ex_style`；L626–628 `if hasattr(self, 'original_style')` 后无条件写回当前 hwnd |
| P0-2 | **进程退出/被杀后目标窗口永久残留。** 没有退出钩子，DWM 边框色和 `WS_THICKFRAME` 不会随进程消失；下次启动也不做残留清理。 | 全文无 `atexit` / `WM_CLOSE` / 启动期恢复逻辑；`main()` L684 只 `app.run()` |
| P0-3 | **Win10 静默失效（最危险）。** `DWMWA_BORDER_COLOR = 34` 只在 Win11 build 22000+ 有效；Win10 上 `DwmSetWindowAttribute` 返回失败，代码不检查 HRESULT → 用户以为「已标记」，实际只被加了 `WS_THICKFRAME`（还改了窗口行为）。安全标记无声失败。 | L11 常量；L452–458 与 L293–305 调用均未检查返回值；L460 `status_label.configure(text=...)` 只在 Python 抛异常时才触发 |
| P0-4 | **最大化 / 最小化窗口定位错误。** 警示条放在 `y - alert_height`，最大化窗口 `y ≈ -8` → 跑到屏幕外；最小化窗口 rect 是 `(-32000,-32000)` → 警示条消失。 | L515 `new_y = y - alert_height`；L504 `GetWindowRect` 无 `IsIconic` / `IsZoomed` 判断 |
| P0-5 | **异常被吞，状态栏是唯一出口。** 裸 `except: pass` 与 `except Exception: pass` 覆盖了样式更新与位置跟踪；即便写了状态栏，也会被下一次 `update_status_message` 覆盖。 | L194 `except: pass`；L230、L534 `except Exception: pass`；L686 覆盖 status |

### P1 —— 体验 / 结构

| # | 问题 | 证据 |
|---|---|---|
| P1-1 | **刷新重建整棵树。** 每次清空再枚举 → 选中项、滚动位置、列表行身份全部丢失，列表闪烁；10 秒一次，用户正在输入时也会被打断。 | L247–251 `for item in self.tree.get_children(): self.tree.delete(item)`；L675–678 `auto_refresh` 每 10 s |
| P1-2 | **无持久化。** 颜色、文字、字号、透明度、闪烁、位置、被标记窗口全在内存字典里，重启即丢。 | L25–32 只有 dict；无任何文件 IO |
| P1-3 | **每窗口一个 16 ms 定时器 + 每 tick 抢 z 序。** 不是「全局 16 ms 一次」，是 N 个窗口各一个；每个 tick 还 `lift()` + 重设 `-topmost`。10 个标记 = 10 个 60 fps 回调 + 持续 z 序抖动。 | L530 `self.after_ids[hwnd] = self.root.after(16, update_position)`；L497–498 `alert_win.lift(); alert_win.attributes('-topmost', True)`；L205–209 每 tick 调 `GetForegroundWindow` 再 `lower()/lift()` |
| P1-4 | **字体族前后不一致。** 初始用 `Arial`，改一次字号后变成 `TkDefaultFont`。 | L549 `font=("Arial", size, bold)` vs L189 `font=('TkDefaultFont', font_size, font_weight)` |
| P1-5 | **输入无校验 + O(n²)。** Spinbox 可键入任意文本，`int(self.text_size.get())` 抛 ValueError 被 L194 吞掉；每次 trace 又对每个 alert 调一次 `update_alert_position()`。 | L186–188、L190–192 trace 回调；L188/L191 调 `update_alert_position()` 内含 L198 的 for 循环 |
| P1-6 | **无 DPI 感知。** 进程未设 DPI awareness，tk 逻辑像素与 `GetWindowRect` 物理像素混用 → 125%/150% 缩放下警示条错位，界面整体模糊。 | 全文无 `SetProcessDpiAwareness`；L504 `GetWindowRect`（物理像素）直接喂给 L521 `geometry()`（逻辑像素） |
| P1-7 | **警示条对比度不足 —— 而这是产品的核心。** 反色背景（`255-r`）+ 原色文字，中灰/深色预设上几乎不可读。文件里已有正确的思路（算亮度选黑/白）但**从未被调用**。 | L443 `reversed_color = f'#{255-r:02x}{255-g:02x}{255-b:02x}'`；L559 `def get_contrasting_text_color` —— 死代码，全文零调用 |
| P1-8 | **计数漂移。** `blamed_count` 只在 `reset_window` 里递减；被标记窗口自己关闭时走 `cleanup_window`（L569）不递减 → 标题长期偏高。 | L378 递增、L592 递减、L532 cleanup 路径无递减 |
| P1-9 | **无标题窗口不可标记。** 过滤条件要求标题非空。 | L255 `if title and class_name` |
| P1-10 | **只能单选。** 无法批量标记 / 批量 Reset。 | L54 `selectmode="browse"` |

### P2 —— 产品缺口 / 包装

- **无搜索/过滤**：1200×800 固定窗口（L22）+ 横竖双滚动条（L40–51）+ 一行塞 5 个 Spinbox（L125–176）→ 拥挤，小屏/高 DPI 直接被裁。
- **无颜色预设**：每次都必须走系统 `colorchooser` 模态框（L335），没有语义预设（红=生产/橙=预发/蓝=测试），没有最近使用。
- **流程割裂且设置是全局的**：必须点 Blame It → 系统取色框 → 再弹一个 Toplevel 输文字（L340–350），三步模态；字号/透明度/闪烁对**所有**被标记窗口共享，想让两个窗口不同字号做不到。
- **无托盘 / 无全局热键**：关掉主窗口工具就没了；切换窗口标记要 Alt-Tab 回主窗口。
- **无障碍为零**：无 Tab 顺序管理、无快捷键、无 focus 环、颜色是唯一语义载体。
- **README 自相矛盾**：标题写 "What is DMZWindow?"、exe 名 `DMZWindow`，仓库名 `blamewindow`；README 说 Python 3.12+，`pyproject.toml` 要求 `>=3.13`；README 链接 `LICENSE` 但仓库里没有该文件（目录只有 `.gitignore/.python-version/README.md/blame.ico/blamewindow.gif/main.py/pyproject.toml/uv.lock`）。

---

## 3. 改进方向

### MVP（v0.1，能完整替代现版）

1. **窗口列表**：增量 diff 刷新（保留选中/滚动/行身份），2 s 周期；搜索框即时过滤（标题 / 类名 / 进程名）。
2. **标记能力**：6 个语义色预设 + 自定义取色；警示文字（可空）；DWM 边框 + 顶部悬浮警示条。
3. **每窗口独立设置**（颜色 / 文字 / 字号 / 粗体 / 不透明度 / 闪烁 / 位置），改动**实时生效**。
4. **状态与恢复**：`map[hwnd]StyleSnapshot`；单窗口 Reset；Clear All；退出 / 托盘退出 / 信号 / 上次异常退出 → 全部还原。
5. **持久化**：`%APPDATA%\blamewindow\state.json`，存规则（exe 路径 / 类名 / 标题）+ 最近使用；重启后自动重匹配并重新应用，匹配不上的标记为「待确认」而不是静默丢弃。
6. **托盘**：图标 + 菜单（显示主窗口 / Clear All / 退出）；关闭主窗口默认最小化到托盘。
7. **全局热键**：`Ctrl+Alt+B` 唤起主窗口（`mygo.GlobalShortcut.Register`，beta.19 已提供，见 §4）。
8. **Win10 明确降级**：检测 build < 22000 时顶部显示 banner「当前系统不支持彩色 DWM 边框，仅显示警示条」，而不是静默失败。

### 不做清单（v0.1 明确排除）

- 不做跨机同步、远程主机识别（那是另一个产品）。
- 不做每窗口字体族 / 自定义字体 / 动效编辑器。
- 不做多语言（v0.1 只英文，中文放 v0.2）。
- 不做多选批量编辑（保留 Clear All；多选放 v0.2）。
- 不做 UWP / 商店应用 / 全屏独占游戏的边框 hack。
- 不做「重绘任意窗口标题栏」这类侵入式改动。
- 非 Windows 不做真实功能，只做 demo backend（见 §4）。

### 交互模型（选窗口 → 设色 → 填文字 → 应用，但**不再是三步模态**）

```
┌ 工具栏 ──────────────────────────────────────────────┐
│ [🔍 搜索窗口]                        [Clear All] [⚙] │
├──────────────┬───────────────────────────────────────┤
│ 已标记 (2)   │  Windows Terminal — 生产数据库        │
│ ● prod-db    │  ───────────────────────────────────  │
│ ● staging    │  颜色  ●红 ●橙 ●蓝 ●黄 ●紫 ●灰 [自选] │
│              │  警示文字  [ PRODUCTION — 2026Q4      ] │
│ 其他 (14)    │  字号 [22] ☑ 粗体  不透明度 [80%]     │
│ ○ cmd.exe    │  闪烁  [1.0 Hz]  位置 [顶部居中 ▾]    │
│ ○ putty      │  ───────────────────────────────────  │
│              │  [ Blame It ]        [ Reset ]        │
└──────────────┴───────────────────────────────────────┘
```

关键变化：
- **控件改动即生效**（乐观更新），`Blame It` 只负责「首次建立标记」；已标记时按钮文案变 `Update`。这直接砍掉现版「先点 Blame It 才能设色」的倒置流程。
- 右侧检查器始终显示「选中窗口的当前标记」，没有选中时显示空状态而不是禁用控件。
- 键盘：`⌘/Ctrl+F` 搜索、`↑↓` 选窗口、`Enter` 标记、`⌘/Ctrl+Z` Reset 选中、`⌘/Ctrl+Shift+B` 全局唤起、`Esc` 收起。
- 空状态：「没有可标记的窗口。打开一个终端试试。」
- 搜索无结果：「没有匹配 “prod” 的窗口。」
- 错误状态：内联 banner（可读、带原因和动作），不是会被覆盖的 status 文本。

---

## 4. MyGo 架构建议

### 目录（沿用 `ref-gpu-hud-mygo` 的扁平 Go 风格）

```
outputs/blamewindow/
  main.go                 mygo.App + 主窗口 + 托盘 + 全局热键
  ui_windowlist.go        左栏：搜索 + 分组列表
  ui_inspector.go         右栏：检查器
  ui_theme.go             Apple 语义 token
  internal/backend/
    backend.go            Backend 接口 + 类型化错误（跨平台）
    windows.go            //go:build windows
    stub.go               //go:build !windows  → demo 数据
    win32/                EnumWindows / DWM / WinEventHook 封装
  internal/rules/         纯逻辑：规则匹配、DIP↔px、对比度、闪烁调度
  docs/DECISION-BRIEF.md
```

### Backend 接口（跨平台唯一契约，纯数据，可单测）

```go
type WindowInfo struct {
    HWND    uintptr
    Title   string
    Class   string
    Process string
    Exe     string
    Rect    Rect // 物理像素
    Min, Max bool
}

type Caps struct { OSBuild int; BorderColor, BorderThickness bool }

type Backend interface {
    Caps() Caps
    List() ([]WindowInfo, error)                     // 增量 diff 由调用方做
    Apply(hwnd uintptr, s Mark) error                // Mark = 颜色/文字/字号/…
    Reset(hwnd uintptr) error
    ResetAll() error
    Watch(onChange func([]uintptr))                  // WinEventHook / demo ticker
}
```

**错误是类型化的**（`ErrDwmUnsupported` / `ErrAccessDenied` / `ErrWindowGone` / `ErrNoTitle`），UI 直接映射到内联 banner —— 这就把 P0-3/P0-5 的「静默失败」在类型层面消灭掉，而不是靠记得检查返回值。

### Win32 细节（`golang.org/x/sys/windows` + `dwmapi`/`user32` LazyDLL）

- **枚举**：`EnumWindows` + `IsWindowVisible` + `GetWindowTextLengthW`/`GetWindowTextW` + `GetClassNameW` + `GetWindowThreadProcessId` + `QueryFullProcessImageNameW`（取 exe，用于持久化匹配）。排除：自身进程、`Progman`/`WorkerW`/`Shell_TrayWnd`、`WS_EX_TOOLWINDOW`。**无标题窗口保留但灰显**（修 P1-9）。
- **加边框**：`SetWindowLongPtrW(hwnd, GWL_STYLE, style|WS_THICKFRAME)`、`GWL_EXSTYLE|WS_EX_WINDOWEDGE`，然后 `SetWindowPos(SWP_NOMOVE|SWP_NOSIZE|SWP_NOZORDER|SWP_NOACTIVATE|SWP_FRAMECHANGED)`。
  - **仅对非最大化窗口加 `WS_THICKFRAME`**（最大化窗口加会溢出屏幕）。
  - **建议 MVP 默认不加 `WS_THICKFRAME`**，只设 DWM 颜色；把「加粗边框」做成显式开关。理由：自绘标题栏的应用（Windows Terminal、Electron 无边框窗）加了会出现双标题栏/内容位移。这是对现版行为的**有意改变**，要写进 README。
- **DWM**：`DwmSetWindowAttribute(hwnd, 34, &colorRef, 4)`，COLORREF = `0x00BBGGRR`；`DwmSetWindowAttribute(hwnd, 37, &uint32(1), 4)` 恢复厚度（用 `uint32` 而非现版的 `c_int`，长度相同但语义正确）。`DWMWA_COLOR_DEFAULT = 0xFFFFFFFF`（恢复默认）、`DWMWA_COLOR_NONE = 0xFFFFFFFE`（不画）。**每个调用都查 HRESULT**。
- **闪烁**：**一个** `time.Ticker`（周期 `1000/(2*freq)` ms）在 Go 侧切换 `DWMWA_BORDER_COLOR`（在 `color` 与 `DWMWA_COLOR_NONE` 之间交替），所有被标记窗口共享。不需要 z 序操作，不碰焦点（彻底去掉 P1-3 的 lift/lower 抖动）。
- **位置跟踪**：`SetWinEventHook(EVENT_OBJECT_LOCATIONCHANGE, …, WINEVENT_OUTOFCONTEXT|WINEVENT_SKIPOWNPROCESS)` 代替轮询；兜底用一个 100 ms ticker 比较 rect（不是 60 fps）。
- **DPI**：`GetWindowRect` 给物理像素；mygo 的 `Rectangle`/`SetBounds` 用 **DIP**（`window.go` 注释：screen coordinates in DIPs）。换算 `dip = px / ScaleFactor`，scale 从 `mygo.Screen.Displays()`（`modules.go:449` `Display.ScaleFactor` + `Bounds`）按警示条所在显示器匹配；`GetDpiForWindow` 作交叉校验。
- **权限（现版完全没考虑的面）**：提权窗口受 UIPI 保护，普通进程 `SetWindowLongPtr` 会 `ERROR_ACCESS_DENIED` → 映射成 `ErrAccessDenied`，提示「以管理员身份运行 blamewindow 才能标记提权窗口」。
- **版本探测**：用 `RtlGetVersion`（`GetVersionEx` 会被 manifest 骗）填 `Caps.OSBuild`。

### 悬浮警示条：推荐 MyGo 原生窗口

```go
w := mygo.NewWindow(mygo.WindowOptions{
    Frameless: true, Transparent: true, AlwaysOnTop: true,
    SkipTaskbar: true, IgnoreMouseEvents: true, DisableFocus: true,
    DisableShadow: true, DisableResize: true,
    CornerRadius: 8, BackgroundColor: "#B00020",
    Content: ui.View(func(c *ui.Context) ui.Element { /* 警示文字 */ }),
})
w.SetBounds(mygo.Rectangle{X: dipX, Y: dipY, Width: dipW, Height: dipH})
```

**依据（源码事实）**：
- `IgnoreMouseEvents` / `SetIgnoreMouseEvents` 在 Windows 上就是 `WS_EX_LAYERED | WS_EX_TRANSPARENT`（`internal/windows/input_region.go:16`），鼠标直接穿透。
- `DisableFocus` 让窗口显示/被点时都不抢焦点、不激活应用 —— `docs-zh/windows.md:58` 明写「适合 HUD 和屏幕边缘感应区」。
- `SkipTaskbar`（Win/Linux）、`DisableShadow` + `DisableResize` + 无 `CornerRadius` 的无边框窗不显示任何系统装饰（`docs-zh/windows.md:58`）。
- 文字排版/抗锯齿/字体回退/DPI 由 mygo 的 GL 文本引擎负责，比 tkinter `Label` 好，且能跟随系统暗色模式与字体。

**不推荐 Win32 layered window（`UpdateLayeredWindow` + GDI/DirectWrite 自绘）**：要自己写文本 shaping、字体回退、ClearType、DPI 缩放、无障碍 —— 全是 mygo 已经做完且测过的。只有当「必须异形/每帧 60 fps 跟随」时才值得，而这两个需求都不成立（位置变化由 WinEventHook 驱动，频率是百毫秒量级）。

**窗口数量的取舍**：每标记一个 mygo 窗口 = 一个 GL 窗口，10 个标记 = 10 个窗口。MVP 采用 **1 标记 : 1 窗口**（与现版结构 1:1，迁移风险最低，直接 `SetBounds`）；把「单全屏透明 overlay 窗口内绘制所有警示条」作为 v0.2 优化，接口层先留 `Overlay` 抽象。

### 线程 / 轮询模型

- mygo 的 UI 在主线程（内部 `onMain`）。**所有 Win32 调用放到 backend 的一个专用 goroutine**（`chan job` 串行化），结果用 signal/memo 回 UI。绝不在 UI 帧里做 Win32 调用（跨进程 `SetWindowLongPtr` 会阻塞）。
- 三个调度器都在 backend goroutine 内用 `time.Ticker` + `select`：`blink`（按需，≤ 5 Hz）、`rectPoll`（100 ms 兜底）、`listRefresh`（2 s，增量 diff）。
- 持久化写盘用 debounce（500 ms），避免拖 slider 时刷盘。

### 清理与退出恢复

四条路径都调 `backend.ResetAll()`：`mygo.App` 正常退出、托盘「退出」、`signal.Notify(SIGINT/SIGTERM)`、窗口关闭事件。
再加**兜底**：`state.json` 里维护 `pending: [{hwnd, style, exstyle}]`；启动时若 `pending` 非空（上次非正常退出），先尝试 Reset 这些残留 hwnd 再重建标记。这条直接修 P0-2。

---

## 5. Apple design / 交互哲学落点

**布局**
- 单窗口，初始 960×640，最小 720×480；左侧列表固定 260 DIP，右侧检查器弹性（类 `NSSplitView`）。
- 无系统标题栏（`Frameless` + 自绘顶栏，或 `TitleBarHidden`），`CornerRadius` 跟随系统（Win11 为 8 DIP，`Window.CornerRadius()` 可读回）。
- 间距用 4 的倍数；行高 32 DIP；分组标题 11 pt secondaryLabel。

**颜色（用语义 token，不发明配色）**
- `background` #FFFFFF / 暗色 #1C1C1E；`secondaryBackground` #F2F2F7 / #2C2C2E；`separator` hairline 1 px；`accent` 系统蓝 #007AFF。
- 语义预设直接用 Apple system colors：红 #FF3B30（生产）、橙 #FF9500（预发）、蓝 #007AFF（测试）、黄 #FFCC00、紫 #AF52DE、灰 #8E8E93。

**排版**
- SF Pro / Segoe UI Variable；正文 13 pt，次要 11 pt，标题 15 pt semibold；数字（字号 / Hz / 百分比）用等宽数字（tabular）。
- 警示条文字用系统字体 + 700 字重，**不再硬编码 Arial**（修 P1-4）。

**警示条对比度（这是安全功能，不是装饰）**
- **废弃「反色」方案**（L443 `255-r`）。改为预设色的深色底 + 白色字（如 `#B00020` / `#FFFFFF`），或按 **WCAG relative luminance**（阈值 0.179，不是现版死代码里的 0.5）选黑/白前景。
- 目标 WCAG AA ≥ 4.5:1。把 `get_contrasting_text_color` 的思路真正接上，并补单测。

**反馈**
- 控件改动立即生效（乐观更新）；后端返回错误时 ≤ 2 s 内回滚并内联显示。
- `Blame It` 成功后：列表行色点淡入 + 行左侧色条；`Reset` 支持 `⌘Z` 撤销一次。
- 闪烁默认 **1 Hz**，上限 3 Hz（现版默认 3 Hz 已到 WCAG 2.3.1 闪烁风险上限；上限保持不变但默认下调）。

**键盘**
- 完整 Tab 环；`⌘F` 搜索、`↑↓` 选行、`Enter` 应用、`⌘.` 取消、`Esc` 关闭浮层；用 `ui.Shortcut` 注册（beta.19 已有）。

**空 / 错状态**
- 空：居中图标 + 一句文案 + 一个主行动按钮，禁用态控件不出现（用空状态替代）。
- 错：inline banner（不是自动消失的 toast）—— 安全类错误必须能被读到；「不支持 / 无权限 / 窗口已关闭」三种文案各自带原因和建议动作。

**无障碍**
- 列表项 `AccessName` 形如「Windows Terminal — 生产数据库，已标记为红色」；mygo `ui` 自带 a11y 支持与 `access_*.go` 测试。
- 颜色不单独承载语义：色点 + 文字标签 + 列表分组三重编码（色盲友好）。
- 对比度 AA；动效遵循系统「减少动态效果」；闪烁默认 1 Hz（见上）。

---

## 6. 风险与验证

**Win10 / Win11 行为差异**
- 属性 34（边框色）与 37（边框厚度）需要 Win11 build 22000+；Win10 上必定失败。→ `Caps.OSBuild` + `Caps.BorderColor` 双闸门，Win10 走「警示条 + 说明 banner」路径，**不静默**。
- 属性 37 写失败不算错误，只置 `Caps.BorderThickness = false`。

**DWM 限制（必须在实机确认，不能假设）**
- 自绘标题栏的应用（Windows Terminal、Electron 无边框窗）DWM 外框通常仍在，但要实测。
- UWP / 商店应用、全屏独占游戏、部分 owner-drawn 窗口的边框可能不可见。
- `WS_THICKFRAME` 会让自绘标题栏的应用重算布局 → 见 §4 的默认关闭建议。
- 提权窗口受 UIPI 限制 → 类型化 `ErrAccessDenied`。

**跨平台编译验证**
- `GOOS=windows GOARCH=amd64 go build ./...`、`GOOS=linux go build ./...`、`GOOS=darwin go build ./...` 三条都要过（stub backend 保证非 Windows 可编译可跑 demo）。
- `golang.org/x/sys/windows` 只允许出现在 `//go:build windows` 文件里；CI 上对两个目标各跑 `go vet`。

**测试策略（四层）**

1. **纯逻辑单测（无 OS，最快）**：`internal/rules` —— 规则匹配（exe/类名/标题 → 是否恢复）、`state.json` 读写与版本迁移、DIP↔px 换算、颜色→对比度（含 WCAG AA 断言）、闪烁调度器（fake clock）。
2. **UI 测试**：fake `Backend` + mygo 的 `apptest`（`apptest.go` 存在）跑交互与快照 —— 选中→改色→`Apply` 被调用；错误→banner 出现；空列表文案；搜索过滤结果数。
3. **Windows 实机验收清单（写进 docs，人工跑）**：
   - Win10 22H2 + Win11 23H2 各一台。
   - 缩放 100% / 150% / 200%，以及双显示器混合缩放。
   - 目标窗口：Windows Terminal、cmd、PuTTY、mstsc、VS Code、管理员 cmd。
   - 状态：正常 / 最大化 / 最小化 / 贴靠（Snap Layouts）/ 虚拟桌面切换。
   - 退出后比对目标窗口 `GetWindowLongPtr` 的 before/after。
4. **自动化「还原正确」验证（针对 P0-1/P0-2）**：加 `--selftest` 子命令 —— 枚举 → 记 style → Apply → Reset → 逐字段比对，不一致退出码非 0。可在实机 CI 里跑，也让「恢复错窗口」这类回归再也无法悄悄溜回来。

**崩溃恢复演练**：`taskkill /F` 后重启，确认 `state.json` 的 `pending` 被消费、目标窗口边框已还原。
