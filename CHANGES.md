# BlameWindow v0.2.0

Go + MyGo 重构版（原 Python tkinter + pywin32 版仍可在 git 历史里查看）。

## 功能

- 给任意 Windows 窗口加彩色 DWM 边框（Windows 11 22000+）+ 悬浮警示条
- 6 个语义色预设（生产/预发/注意/测试/信息/特殊）
- 警示文字、字号 8–24、粗体、透明度 0–90%、闪烁 0.5–5 Hz、位置（左/中/右）
- 设置实时生效并持久化到 `%APPDATA%\blamewindow\config.json`
- 窗口列表搜索 + 每 10 秒自动刷新 + 已标记优先 + 已标记圆点/徽标
- 每窗口独立状态；Reset 只还原当前窗口；全部还原；窗口关闭自动清理；退出自动还原
- Win10 明确提示不支持 DWM 着色，不再静默失败
- 深色胶囊警示条（颜色条 + 白字，对比度稳定），只在目标窗口前台时显示
- 非 Windows 提供 demo backend，UI 可在 Linux 上测试与截图

## 测试 / CI

- `go test ./...`：winapi 纯逻辑与 fake backend 测试 + `ui.NewTester` 交互测试（窗口列表、标记/更新/还原、搜索、设置实时生效、错误 banner、窗口关闭清理、配置读写）
- `go vet ./...`、`GOOS=windows go vet ./...`、`mygo vet .`
- GitHub Actions：Linux 跑测试/vet/双平台构建；Windows 跑测试/vet/构建并执行 `blamewindow.exe --version`
- 推 `v*` tag 自动构建并发布 `blamewindow-windows-amd64.exe` / `.zip` 与 `blamewindow-linux-amd64`

## 已知限制

- Windows 实机 DWM 边框/警示条跟随需手动验证（CI runner 无交互桌面）
- Windows Terminal / Electron 无边框窗口 / 管理员窗口（UIPI）行为需实机确认
