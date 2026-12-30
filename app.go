package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"blamewindow/internal/winapi"
)

type preset struct {
	Name string
	Hex  string
	RGB  winapi.Color
}

var presets = []preset{
	{"红 · 生产", "#FF453A", winapi.Color{0xFF, 0x45, 0x3A}},
	{"橙 · 预发", "#FF9F0A", winapi.Color{0xFF, 0x9F, 0x0A}},
	{"黄 · 注意", "#FFD60A", winapi.Color{0xFF, 0xD6, 0x0A}},
	{"绿 · 测试", "#30D158", winapi.Color{0x30, 0xD1, 0x58}},
	{"蓝 · 信息", "#0A84FF", winapi.Color{0x0A, 0x84, 0xFF}},
	{"紫 · 特殊", "#BF5AF2", winapi.Color{0xBF, 0x5A, 0xF2}},
}

type row struct {
	Info   winapi.WindowInfo
	Marked bool
	Color  winapi.Color
}

type config struct {
	TextSize     float64 `json:"textSize"`
	Bold         bool    `json:"bold"`
	Transparency float64 `json:"transparency"`
	BlinkHz      float64 `json:"blinkHz"`
	Position     int     `json:"position"`
	ColorIndex   int     `json:"colorIndex"`
}

type App struct {
	backend winapi.Backend
	ctx     *ui.Context

	windows  *ui.Signal[[]winapi.WindowInfo]
	marks    *ui.Signal[[]winapi.Mark]
	query    *ui.Signal[string]
	filtered *ui.Memo[[]row]
	selected *ui.Signal[string]

	textSize     *ui.Signal[float64]
	bold         *ui.Signal[bool]
	transparency *ui.Signal[float64]
	blinkHz      *ui.Signal[float64]
	position     *ui.Signal[int]
	colorIndex   *ui.Signal[int]
	alertText    *ui.Signal[string]

	errMsg  *ui.Signal[string]
	notice  *ui.Signal[string]
	started bool
	win     *mygo.Window
}

func newApp(backend winapi.Backend) *App {
	cfg := loadConfig()
	a := &App{
		backend:      backend,
		windows:      ui.NewSignalFunc([]winapi.WindowInfo(nil), slices.Equal),
		marks:        ui.NewSignalFunc([]winapi.Mark(nil), nil),
		query:        ui.NewSignal(""),
		selected:     ui.NewSignal(""),
		textSize:     ui.NewSignal(cfg.TextSize),
		bold:         ui.NewSignal(cfg.Bold),
		transparency: ui.NewSignal(cfg.Transparency),
		blinkHz:      ui.NewSignal(cfg.BlinkHz),
		position:     ui.NewSignal(cfg.Position),
		colorIndex:   ui.NewSignal(cfg.ColorIndex),
		alertText:    ui.NewSignal(""),
		errMsg:       ui.NewSignal(""),
		notice:       ui.NewSignal(""),
	}
	a.filtered = ui.NewMemoFunc(func() []row {
		q := strings.ToLower(strings.TrimSpace(a.query.Get()))
		marked := map[uintptr]winapi.Color{}
		for _, m := range a.marks.Get() {
			marked[m.HWND] = m.Color
		}
		out := make([]row, 0, len(a.windows.Get()))
		for _, w := range a.windows.Get() {
			if q != "" && !strings.Contains(strings.ToLower(w.Title), q) && !strings.Contains(strings.ToLower(w.Class), q) && !strings.Contains(strings.ToLower(fmt.Sprintf("%x", w.HWND)), q) {
				continue
			}
			c, ok := marked[w.HWND]
			out = append(out, row{Info: w, Marked: ok, Color: c})
		}
		// Marked windows first, then alphabetical.
		slices.SortStableFunc(out, func(x, y row) int {
			if x.Marked != y.Marked {
				if x.Marked {
					return -1
				}
				return 1
			}
			return strings.Compare(strings.ToLower(x.Info.Title), strings.ToLower(y.Info.Title))
		})
		return out
	}, nil)
	return a
}

func (a *App) style() winapi.Style {
	pos := "top-middle"
	switch a.position.Get() {
	case 0:
		pos = "top-left"
	case 2:
		pos = "top-right"
	}
	return winapi.Style{
		TextSize:     int(a.textSize.Get()),
		Bold:         a.bold.Get(),
		Transparency: int(a.transparency.Get()),
		BlinkHz:      a.blinkHz.Get(),
		Position:     pos,
	}
}

func (a *App) view() {
	a.ctx = ui.Current()
	ui.OnCleanup(func() { a.backend.ResetAll() })
	ui.Watch(func() winapi.Style { return a.style() }, func(st, prev winapi.Style) {
		if st != prev {
			a.backend.UpdateAll(st)
			a.saveConfig()
		}
	})
	if !a.started {
		a.started = true
		a.backend.SetOnGone(func(hwnd uintptr) {
			if a.ctx != nil {
				a.ctx.Post(func() {
					a.refreshMarks()
					a.refreshWindows()
					a.notice.Set(fmt.Sprintf("窗口 0x%X 已关闭，标记已移除", hwnd))
				})
			}
		})
		ctx := a.ctx
		go a.autoRefresh(ctx)
		go func() {
			ws, err := a.backend.ListWindows()
			ctx.Post(func() {
				if err != nil {
					a.errMsg.Set(err.Error())
					return
				}
				a.windows.Set(ws)
				if len(ws) > 0 && a.selected.Peek() == "" {
					a.selected.Set(fmt.Sprintf("%x", ws[0].HWND))
				}
			})
		}()
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		a.topBar()
		ui.Show(func() bool { return !a.backend.Caps().DWMColor }, func() {
			ui.Row().Style(s.Padding(6, 16), s.Background(s.Palette.Warning.Alpha(0.16))).Children(func() {
				ui.Text("当前 Windows 版本不支持 DWM 边框着色（需要 Windows 11 22000+）；仍可创建警示条。").Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
			})
		})
		ui.Split(ui.NewSignal[float32](300), a.sidebar, a.inspector).Reset(300).Style(s.Grow(1), s.Width(s.Fill))
	})
}

func (a *App) topBar() {
	ui.Row().Style(s.Padding(12, 16), s.Gap(10), s.Align(s.Center), s.Background(s.Palette.Background)).Children(func() {
		ui.Text("BlameWindow").Style(s.FontSize(18), s.FontWeight(s.Bold))
		ui.Text(func() string {
			n := len(a.marks.Get())
			if n == 0 {
				return "尚未标记窗口"
			}
			return fmt.Sprintf("已标记 %d 个窗口", n)
		}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		ui.Spacer()
		ui.Show(func() bool { return len(a.marks.Get()) > 0 }, func() {
			ui.Button("全部还原").OnClick(func() {
				a.backend.ResetAll()
				a.refreshMarks()
				a.notice.Set("已还原全部窗口")
			})
		})
		ui.Button("刷新列表").OnClick(a.refreshWindows)
	})
}

func (a *App) sidebar() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface), s.Padding(12), s.Gap(8)).Children(func() {
		ui.SearchField(a.query).Label("搜索窗口").Placeholder("搜索标题、类名或 HWND…")
		ui.Text(func() string { return fmt.Sprintf("%d 个窗口", len(a.filtered.Get())) }).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		ui.Show(func() bool { return len(a.filtered.Get()) == 0 }, func() {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
				ui.Text("没有匹配的窗口").Style(s.FontSize(13), s.FontWeight(s.Medium))
				ui.Text("换个关键词，或点「刷新列表」").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			})
		}, func() {
			ui.List(a.filtered, func(r row) string {
				return fmt.Sprintf("%x", r.Info.HWND)
			}, func(r row, lr ui.ListRow) {
				ui.Row().Style(s.Padding(6, 8), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Show(func() bool { return r.Marked }, func() {
						ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(s.Hex(fmt.Sprintf("#%02X%02X%02X", r.Color[0], r.Color[1], r.Color[2]))))
					}, func() {
						ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(s.Palette.Border))
					})
					ui.Column().Style(s.Grow(1), s.Gap(1)).Children(func() {
						ui.Text(r.Info.Title).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1))
						ui.Text(fmt.Sprintf("0x%X · %s", r.Info.HWND, r.Info.Class)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
					ui.Show(func() bool { return r.Marked }, func() {
						ui.Text("已标记").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(s.Palette.Accent))
					})
				})
			}).Select(a.selected).RowHeight(46).Label("窗口列表").Style(s.Grow(1))
		})
	})
}

func (a *App) selectedHWND() uintptr {
	s := a.selected.Get()
	if s == "" {
		return 0
	}
	var h uintptr
	_, _ = fmt.Sscanf(s, "%x", &h)
	return h
}

func (a *App) selectedWindow() *winapi.WindowInfo {
	hwnd := a.selectedHWND()
	for _, w := range a.windows.Get() {
		if w.HWND == hwnd {
			cp := w
			return &cp
		}
	}
	return nil
}

func (a *App) selectedMark() *winapi.Mark {
	hwnd := a.selectedHWND()
	for _, m := range a.marks.Get() {
		if m.HWND == hwnd {
			cp := m
			return &cp
		}
	}
	return nil
}

func (a *App) inspector() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(18), s.Gap(14)).Children(func() {
		ui.Show(func() bool { return a.errMsg.Get() != "" }, func() {
			ui.Row().Style(s.Padding(8, 12), s.Background(s.Palette.Danger.Alpha(0.14)), s.Radius(8)).Children(func() {
				ui.Text(func() string { return a.errMsg.Get() }).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
		})
		ui.Show(func() bool { return a.notice.Get() != "" }, func() {
			ui.Row().Style(s.Padding(8, 12), s.Background(s.Palette.Success.Alpha(0.14)), s.Radius(8)).Children(func() {
				ui.Text(func() string { return a.notice.Get() }).Style(s.FontSize(12), s.TextColor(s.Palette.Success))
			})
		})
		ui.Show(func() bool { return a.selectedWindow() != nil }, func() {
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Text("选中的窗口").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
				ui.Text(func() string {
					if w := a.selectedWindow(); w != nil {
						return w.Title
					}
					return ""
				}).Style(s.FontSize(17), s.FontWeight(s.Semibold), s.LineHeight(1.3))
				ui.Text(func() string {
					if w := a.selectedWindow(); w != nil {
						return fmt.Sprintf("HWND 0x%X · %s", w.HWND, w.Class)
					}
					return ""
				}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			})
			ui.Divider()
			a.colorSection()
			a.alertSection()
			a.settingsSection()
			ui.Spacer()
			ui.Divider()
			ui.Row().Style(s.Gap(10), s.Align(s.Center), s.PaddingTop(2)).Children(func() {
				ui.Text(func() string {
					if m := a.selectedMark(); m != nil {
						return "此窗口已标记；修改颜色/文字后点「更新标记」"
					}
					return "选好颜色和警示文字后点 Blame It"
				}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1))
				ui.Button("还原此窗口").OnClick(a.resetSelected)
				ui.PrimaryButton(func() string {
					if a.selectedMark() != nil {
						return "更新标记"
					}
					return "Blame It"
				}).OnClick(a.applyMark)
			})
		}, func() {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
				ui.Text("从左侧选择一个窗口").Style(s.FontSize(15), s.FontWeight(s.Medium))
				ui.Text("选颜色、写警示文字，然后点 Blame It。").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

func (a *App) colorSection() {
	ui.Column().Style(s.Gap(8)).Children(func() {
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			ui.Text("颜色").Style(s.FontSize(12), s.FontWeight(s.Semibold))
			ui.Spacer()
			ui.Text(func() string { return presets[a.colorIndex.Get()].Name }).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			for i, p := range presets {
				idx := i
				ui.Button("").Label(p.Name).Tooltip(p.Name).Style(
					s.Width(28), s.Height(28), s.Radius(14), s.Background(s.Hex(p.Hex)),
					s.BorderWidth(2),
					s.BorderColor(func() s.Color {
						if a.colorIndex.Get() == idx {
							return s.Palette.Text
						}
						return s.Palette.Background
					}),
				).OnClick(func() {
					a.colorIndex.Set(idx)
					a.saveConfig()
				})
			}
		})
	})
}

func (a *App) alertSection() {
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text("警示文字").Style(s.FontSize(12), s.FontWeight(s.Semibold))
		ui.TextInput(a.alertText).Placeholder("例如 PRODUCTION · 不要重启").Label("警示文字输入")
		ui.Text("悬浮在目标窗口上方；留空则只显示边框颜色。").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
}

func (a *App) settingsSection() {
	ui.Column().Style(s.Gap(10)).Children(func() {
		ui.Text("外观与行为").Style(s.FontSize(12), s.FontWeight(s.Semibold))
		a.settingRow("字号", func() {
			ui.Stepper(a.textSize, 8, 24, 1).Label("字号")
			ui.Text(func() string { return fmt.Sprintf("%d", int(a.textSize.Get())) }).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		a.settingRow("粗体", func() {
			ui.Switch(a.bold, "").Label("粗体")
		})
		a.settingRow("透明度", func() {
			ui.Slider(a.transparency, 0, 90).Label("透明度").Style(s.Width(220))
			ui.Text(func() string { return fmt.Sprintf("%d%%", int(a.transparency.Get())) }).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		a.settingRow("闪烁频率", func() {
			ui.Slider(a.blinkHz, 0.5, 5).Label("闪烁频率").Style(s.Width(220))
			ui.Text(func() string { return fmt.Sprintf("%.1f Hz", a.blinkHz.Get()) }).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		})
		a.settingRow("警示条位置", func() {
			ui.Segmented(a.position, "左", "中", "右").Label("警示条位置")
		})
	})
}

func (a *App) settingRow(label string, control func()) {
	ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.Width(96))
		ui.Row().Style(s.Grow(1), s.Gap(10), s.Align(s.Center), s.Justify(s.Start)).Children(control)
	})
}

func (a *App) applyMark() {
	w := a.selectedWindow()
	if w == nil {
		a.errMsg.Set("请先从左侧选择一个窗口")
		return
	}
	text := strings.TrimSpace(a.alertText.Get())
	color := presets[a.colorIndex.Get()].RGB
	if err := a.backend.Apply(w.HWND, text, color, a.style()); err != nil {
		a.errMsg.Set(err.Error())
		return
	}
	a.errMsg.Set("")
	a.notice.Set(fmt.Sprintf("已标记：%s", w.Title))
	a.refreshMarks()
	a.saveConfig()
}

func (a *App) resetSelected() {
	hwnd := a.selectedHWND()
	if hwnd == 0 {
		a.errMsg.Set("请先从左侧选择一个窗口")
		return
	}
	if err := a.backend.Reset(hwnd); err != nil {
		a.errMsg.Set(err.Error())
		return
	}
	a.errMsg.Set("")
	a.notice.Set("已还原窗口边框与警示条")
	a.refreshMarks()
}

func (a *App) refreshMarks() {
	a.marks.Set(a.backend.Marks())
}

func (a *App) refreshWindows() {
	ctx := a.ctx
	if ctx == nil {
		return
	}
	go func() {
		ws, err := a.backend.ListWindows()
		ctx.Post(func() {
			if err != nil {
				a.errMsg.Set(err.Error())
				return
			}
			sel := a.selected.Peek()
			a.windows.Set(ws)
			found := false
			for _, w := range ws {
				if fmt.Sprintf("%x", w.HWND) == sel {
					found = true
					break
				}
			}
			if !found {
				if len(ws) > 0 {
					a.selected.Set(fmt.Sprintf("%x", ws[0].HWND))
				} else {
					a.selected.Set("")
				}
			}
		})
	}()
}

func (a *App) autoRefresh(ctx *ui.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for range t.C {
		ws, err := a.backend.ListWindows()
		if err != nil {
			continue
		}
		ctx.Post(func() {
			sel := a.selected.Peek()
			a.windows.Set(ws)
			found := false
			for _, w := range ws {
				if fmt.Sprintf("%x", w.HWND) == sel {
					found = true
					break
				}
			}
			if !found {
				if len(ws) > 0 {
					a.selected.Set(fmt.Sprintf("%x", ws[0].HWND))
				} else {
					a.selected.Set("")
				}
			}
			a.refreshMarks()
		})
	}
}

var configPathOverride string

func configPath() string {
	if configPathOverride != "" {
		return configPathOverride
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "blamewindow", "config.json")
}

func loadConfig() config {
	c := config{TextSize: 16, Bold: true, Transparency: 15, BlinkHz: 1, Position: 1, ColorIndex: 0}
	path := configPath()
	if path == "" {
		return c
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	var loaded config
	if err := json.Unmarshal(data, &loaded); err != nil {
		return c
	}
	if loaded.TextSize < 8 || loaded.TextSize > 24 {
		loaded.TextSize = 16
	}
	if loaded.Transparency < 0 || loaded.Transparency > 90 {
		loaded.Transparency = 15
	}
	if loaded.BlinkHz < 0.5 || loaded.BlinkHz > 5 {
		loaded.BlinkHz = 1
	}
	if loaded.Position < 0 || loaded.Position > 2 {
		loaded.Position = 1
	}
	if loaded.ColorIndex < 0 || loaded.ColorIndex >= len(presets) {
		loaded.ColorIndex = 0
	}
	return loaded
}

func (a *App) saveConfig() {
	path := configPath()
	if path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	data, _ := json.MarshalIndent(config{
		TextSize:     a.textSize.Peek(),
		Bold:         a.bold.Peek(),
		Transparency: a.transparency.Peek(),
		BlinkHz:      a.blinkHz.Peek(),
		Position:     a.position.Peek(),
		ColorIndex:   a.colorIndex.Peek(),
	}, "", "  ")
	_ = os.WriteFile(path, data, 0o644)
}

func runGUI() {
	backend := winapi.New()
	a := newApp(backend)
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "BlameWindow",
			Width:     1040,
			Height:    700,
			MinWidth:  860,
			MinHeight: 560,
			Content:   ui.View(a.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "blamewindow:", err)
		os.Exit(1)
	}
}
