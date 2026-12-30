# BlameWindow

给任意 Windows 窗口加**彩色边框 + 悬浮警示条**的桌面工具：把生产、预发、测试的 RDP / Windows Terminal / PuTTY 窗口一眼区分开，避免在错的窗口里敲命令。

用 Go + [MyGo](https://github.com/egoist/mygo)（v1.0.0-beta.19，native `ui`，无 webview）重写 `jstdlee/blamewindow`（原 Python tkinter + pywin32 + DWM 版）。

## Target

- **用户**：SRE / 运维 / 后端，一台机器挂 3–10 个终端窗口，生产和测试混在一起。
- **核心 JTBD**：
  1. 动手前 1 秒看出哪个是生产窗口；
  2. 标记要黏在窗口上（移动、最大化、切回来仍在）；
  3. 还原/退出后不留痕迹。
- **成功指标**：冷启动到完成标记 < 10s；退出后窗口外观还原 100%；额外 CPU < 1%；不静默失败。

## 上游不足（相对 ref-blamewindow/main.py）

- **P0**
  - `original_style` 是实例级单字段（L419–420），每次 Blame 覆盖；Reset 无条件写回当前窗口（L626–628）→ 恢复错窗口。
  - 无退出/清理钩子，进程被杀后 DWM 边框与 `WS_THICKFRAME` 永久残留。
  - `DWMWA_BORDER_COLOR=34` 只在 Windows 11 22000+ 有效，返回值从不检查（L452）→ Win10 上静默失效。
  - 最大化/最小化时 `new_y = y - alert_height`（L515）把警示条放到屏幕外。
  - 多处 `except: pass` 吞异常（L194、L230、L534）。
- **P1**：每 10 秒清空整棵树（L247–251）；无持久化；每窗口 16ms 定时器 + 反复 lift（L530、L497）；字体族 Arial/TkDefaultFont 混用；输入无校验且 O(n²)；无 DPI 感知；警示条反色对比度不足（`get_contrasting_text_color` 是死代码）；`blamed_count` 窗口自行关闭时不递减；无标题窗口不可标记。
- **P2**：无搜索、无颜色预设、三步模态流程、无托盘/热键、无障碍为零。

## 本版改进（MVP）

- **Go + MyGo native UI（无 webview）**：左侧窗口列表（搜索、已标记优先、彩色圆点 + 「已标记」）、右侧检查器（6 个语义色预设、警示文字、字号/粗体/透明度/闪烁/位置、底部操作栏）。
- **正确的窗口生命周期**：`map[hwnd]*mark` 每窗口独立；Reset 只动当前窗口；退出/关闭窗口时 `ResetAll`；目标窗口消失自动清理并提示。
- **DWM 检测**：`RtlGetNtVersionNumbers` 判断 build ≥ 22000；Win10 明确显示警告条，不再静默失败；`DwmSetWindowAttribute` 返回值检查，失败映射为 `ErrAccessDenied` / `ErrDwmUnsupported`。
- **不再改窗口 style**：默认只设置 DWM 边框颜色（+ 厚度 3），不强行加 `WS_THICKFRAME`，避免自绘标题栏应用出现双标题栏/内容位移；Reset 设回 `DWMWA_COLOR_DEFAULT` + 厚度 1。
- **悬浮警示条**：每个标记一个 MyGo 透明无边框置顶窗口（`Frameless/Transparent/AlwaysOnTop/SkipTaskbar/IgnoreMouseEvents/DisableFocus/DisableShadow/CornerRadius:10`），深色胶囊 + 左侧颜色条 + 白字（固定对比度，不再反色）；只在目标窗口处于前台时显示；跟随窗口移动/最大化（33ms ticker + DPI 换算）；最小化/切走自动隐藏。
- **闪烁**：单个 ticker 统一驱动，边框在所选色与 `DWMWA_COLOR_NONE` 间切换；频率 0.5–5 Hz。
- **设置实时生效**：字号 8–24、粗体、透明度 0–90、闪烁、位置（左/中/右）改动即对所有已标记窗口生效；配置持久化到 `%APPDATA%\blamewindow\config.json`。
- **错误不吞**：Apply/Reset 错误显示在检查器顶部 banner；成功/移除显示 notice。
- **自动刷新**：窗口列表每 10s 刷新，保留选中；搜索按标题/类名/HWND 过滤。

## 架构

```
main.go                        入口（--version / --help）
app.go                         MyGo native UI：窗口列表 / 检查器 / 设置 / 状态
internal/winapi/types.go       Backend 接口、WindowInfo、Style、Color、Caps、错误
internal/winapi/backend_windows.go   Win32：EnumWindows、DWM、MyGo 警示条、ticker
internal/winapi/backend_other.go     非 Windows demo backend（固定假窗口，供 UI 测试）
app_test.go                    ui.NewTester 交互测试
preview_test.go                render.Still 截图（BLAMEWINDOW_SHOT）
docs/DECISION-BRIEF.md         pragmatic-engineer 决策简报
docs/screenshot.png            CPU 渲染界面截图
```

- Windows 后端只在 `//go:build windows` 编译；Linux/macOS 用 demo backend，保证 `go test`、UI 迭代与截图可跨平台。
- Win32 调用全部走 `golang.org/x/sys/windows` 的 LazySystemDLL，无 cgo；`GOOS=windows go build` 可在 Linux 交叉编译。

## Build / Run / Test

```bash
cd outputs/blamewindow
go test ./...                 # UI 测试 + 逻辑测试（demo backend）
go vet ./...                  # 普通 vet
mygo vet .                    # MyGo native UI 反模式检查
go build -o bin/blamewindow . # Linux demo
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o bin/blamewindow.exe .  # Windows 实机
```

Windows 上运行 `bin/blamewindow.exe`（当前交叉编译产物已放在 `bin/`）。需要 Windows 11 22000+ 才有 DWM 边框着色；Win10 只显示警示条并给出提示。

## 测试与 CI / 发布

- 测试共 12 个（`go test ./...`）：
  - `blamewindow`（`ui.NewTester`）：窗口列表加载与标记/更新/还原、搜索过滤与全部还原、配置读写与越界钳制、设置实时生效、Apply 失败 banner、窗口关闭清理提示。
  - `internal/winapi`：`normalizeStyle` 钳制、`halfPeriod`、`overlaySize`、fake backend 生命周期、窗口消失回调。
  - 覆盖率：`blamewindow` 79.2%、`internal/winapi` 98.8%（Linux fake backend；Windows 后端在 Windows CI 只做编译/vet）。
- GitHub Actions：
  - `.github/workflows/ci.yml`：push main / PR / 手动触发。Linux 跑 `go test -cover`、`go vet`、`mygo vet .`、Linux 构建、Windows 交叉编译；Windows 跑 `go test`、`go vet`、`go build`、`blamewindow.exe --version` 并上传 exe。
  - `.github/workflows/release.yml`：推 `v*` tag 触发；校验 tag 与 `main.go` 的 `version` 一致 → 测试/vet → 构建 Windows exe + Linux demo → 打包 zip → `gh release create` 上传 `blamewindow-windows-amd64.zip`、`blamewindow.exe`、`blamewindow-linux-amd64`。
- 发布步骤：`git tag v0.2.0 && git push origin v0.2.0`，然后 `gh run watch`。

## 已知限制 / 待验证

- Windows 实机未跑：DWM 边框在 Windows Terminal / Electron 无边框窗口 / 管理员窗口（UIPI）上的行为需实机确认；`ErrAccessDenied` 已做提示。
- 交叉编译通过（`GOOS=windows go build`），`go vet`（含 windows 目标）通过；本机 Linux 只能跑 demo backend + UI tester + CPU 渲染截图。
- 本机 Xvfb 下 MyGo 真实窗口只得到 1x1（官方示例同样），真实窗口交互待桌面/Windows 复核。
- 未做：托盘、全局热键、多选批量、自定义字体、跨机同步、重启后按窗口重新匹配恢复标记。
