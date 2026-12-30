package main

import (
	"os"
	"testing"
	"time"

	"blamewindow/internal/winapi"
	"github.com/egoist/mygo/ui"
)

func pump(tt *ui.Tester, cond func() bool) bool {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

func TestWindowListAndBlameFlow(t *testing.T) {
	backend := winapi.NewFake()
	a := newApp(backend)
	tt := ui.NewTester(a.view, 1040, 700)
	if !pump(tt, func() bool { return len(a.windows.Peek()) > 0 }) {
		t.Fatalf("windows did not load; texts=%q", tt.Texts())
	}
	if !tt.HasText("PROD-01 — ssh deploy@10.0.1.12") {
		t.Fatalf("missing fake window: %q", tt.Texts())
	}
	if err := tt.Click("STAGING — ssh deploy@10.0.2.20"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Focus("警示文字输入"); err != nil {
		t.Fatal(err)
	}
	tt.Type("STAGING · 不要重启")
	if err := tt.Click("绿 · 测试"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Blame It"); err != nil {
		t.Fatal(err)
	}
	if got := len(backend.Marks()); got != 1 {
		t.Fatalf("marks=%d", got)
	}
	if !tt.HasText("已标记 1 个窗口") {
		t.Fatalf("count not updated: %q", tt.Texts())
	}
	if !tt.HasText("更新标记") {
		t.Fatalf("button should switch to update: %q", tt.Texts())
	}
	if err := tt.Click("还原此窗口"); err != nil {
		t.Fatal(err)
	}
	if got := len(backend.Marks()); got != 0 {
		t.Fatalf("marks after reset=%d", got)
	}
}

func TestSearchAndResetAll(t *testing.T) {
	backend := winapi.NewFake()
	a := newApp(backend)
	tt := ui.NewTester(a.view, 1040, 700)
	if !pump(tt, func() bool { return len(a.windows.Peek()) > 0 }) {
		t.Fatal("windows did not load")
	}
	// Mark two windows via backend + refresh.
	_ = backend.Apply(0x101, "PROD", winapi.Color{255, 69, 58}, winapi.DefaultStyle())
	_ = backend.Apply(0x102, "STAGING", winapi.Color{48, 209, 88}, winapi.DefaultStyle())
	a.refreshMarks()
	if !tt.HasText("已标记 2 个窗口") {
		t.Fatalf("count: %q", tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("全部还原"); err != nil {
		t.Fatal(err)
	}
	if got := len(backend.Marks()); got != 0 {
		t.Fatalf("marks after reset all=%d", got)
	}
	if err := tt.Focus("搜索窗口"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Grafana")
	if len(a.filtered.Peek()) != 1 || a.filtered.Peek()[0].Info.Title != "Grafana — Production overview" {
		t.Fatalf("search filter wrong: %+v", a.filtered.Peek())
	}
}

func TestConfigRoundTripAndClamp(t *testing.T) {
	dir := t.TempDir()
	old := configPathOverride
	configPathOverride = dir + "/config.json"
	defer func() { configPathOverride = old }()
	// defaults when missing
	c := loadConfig()
	if c.TextSize != 16 || !c.Bold || c.Position != 1 {
		t.Fatalf("defaults = %+v", c)
	}
	// out of range values clamp
	if err := os.WriteFile(configPathOverride, []byte(`{"textSize":99,"bold":false,"transparency":200,"blinkHz":99,"position":9,"colorIndex":99}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c = loadConfig()
	if c.TextSize != 16 || c.Transparency != 15 || c.BlinkHz != 1 || c.Position != 1 || c.ColorIndex != 0 {
		t.Fatalf("clamped = %+v", c)
	}
	a := newApp(winapi.NewFake())
	a.textSize.Set(20)
	a.transparency.Set(30)
	a.position.Set(2)
	a.colorIndex.Set(3)
	a.saveConfig()
	got := loadConfig()
	if got.TextSize != 20 || got.Transparency != 30 || got.Position != 2 || got.ColorIndex != 3 {
		t.Fatalf("roundtrip = %+v", got)
	}
}

func TestSettingsLiveUpdateAndUpdateMark(t *testing.T) {
	backend := winapi.NewFake()
	a := newApp(backend)
	tt := ui.NewTester(a.view, 1040, 700)
	if !pump(tt, func() bool { return len(a.windows.Peek()) > 0 }) {
		t.Fatal("windows did not load")
	}
	if err := tt.Click("PROD-01 — ssh deploy@10.0.1.12"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Focus("警示文字输入"); err != nil {
		t.Fatal(err)
	}
	tt.Type("PROD")
	if err := tt.Click("Blame It"); err != nil {
		t.Fatal(err)
	}
	if got := len(backend.Marks()); got != 1 {
		t.Fatalf("marks=%d", got)
	}
	// Update text through the button.
	a.alertText.Set("PROD · DO NOT TOUCH")
	tt.Frame()
	if err := tt.Click("更新标记"); err != nil {
		t.Fatal(err)
	}
	if got := backend.Marks()[0].Text; got != "PROD · DO NOT TOUCH" {
		t.Fatalf("updated text=%q", got)
	}
	// Style changes apply live via ui.Watch.
	a.textSize.Set(20)
	a.transparency.Set(40)
	a.position.Set(2)
	pump(tt, func() bool { return backend.Marks()[0].Style.TextSize == 20 })
	st := backend.Marks()[0].Style
	if st.TextSize != 20 || st.Transparency != 40 || st.Position != "top-right" {
		t.Fatalf("live style = %+v", st)
	}
}

type failingBackend struct{ winapi.Backend }

func (failingBackend) Apply(hwnd uintptr, text string, color winapi.Color, st winapi.Style) error {
	return winapi.ErrAccessDenied
}

func TestApplyErrorShowsBanner(t *testing.T) {
	backend := failingBackend{winapi.NewFake()}
	a := newApp(backend)
	tt := ui.NewTester(a.view, 1040, 700)
	if !pump(tt, func() bool { return len(a.windows.Peek()) > 0 }) {
		t.Fatal("windows did not load")
	}
	if err := tt.Click("Blame It"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("无法修改该窗口（可能是管理员窗口或受保护窗口）") {
		t.Fatalf("error banner missing: %q", tt.Texts())
	}
	if len(backend.Marks()) != 0 {
		t.Fatal("should not mark on failure")
	}
}

func TestWindowGoneRemovesMarkAndNotifies(t *testing.T) {
	backend := winapi.NewFake()
	a := newApp(backend)
	tt := ui.NewTester(a.view, 1040, 700)
	if !pump(tt, func() bool { return len(a.windows.Peek()) > 0 }) {
		t.Fatal("windows did not load")
	}
	ws := a.windows.Peek()
	if err := tt.Click(ws[0].Title); err != nil {
		t.Fatal(err)
	}
	_ = backend.Apply(ws[0].HWND, "X", winapi.Color{255, 0, 0}, winapi.DefaultStyle())
	a.refreshMarks()
	if len(a.marks.Peek()) != 1 {
		t.Fatal("mark not set")
	}
	fb, ok := backend.(interface{ SimulateGone(uintptr) })
	if !ok {
		t.Fatal("fake backend missing SimulateGone")
	}
	fb.SimulateGone(ws[0].HWND)
	if !pump(tt, func() bool { return len(a.marks.Peek()) == 0 && a.notice.Peek() != "" }) {
		t.Fatalf("gone not handled: marks=%d notice=%q", len(a.marks.Peek()), a.notice.Peek())
	}
	if !tt.HasText("已关闭") {
		t.Fatalf("notice missing: %q", tt.Texts())
	}
}
