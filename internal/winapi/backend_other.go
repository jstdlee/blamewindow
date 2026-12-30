//go:build !windows

package winapi

import (
	"sync"
	"time"
)

// fakeBackend is the demo/test backend on non-Windows systems.
type fakeBackend struct {
	mu      sync.Mutex
	windows []WindowInfo
	marks   map[uintptr]Mark
	onGone  func(uintptr)
}

func New() Backend {
	return &fakeBackend{
		windows: []WindowInfo{
			{HWND: 0x101, Class: "ConsoleWindowClass", Title: "PROD-01 — ssh deploy@10.0.1.12"},
			{HWND: 0x102, Class: "ConsoleWindowClass", Title: "STAGING — ssh deploy@10.0.2.20"},
			{HWND: 0x103, Class: "CASCADIA_HOSTING_WINDOW_CLASS", Title: "PowerShell 7 — logs"},
			{HWND: 0x104, Class: "CabinetWClass", Title: "D:\\Deploy"},
			{HWND: 0x105, Class: "Chrome_WidgetWin_1", Title: "Grafana — Production overview"},
		},
		marks: make(map[uintptr]Mark),
	}
}

func (b *fakeBackend) ListWindows() ([]WindowInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]WindowInfo, len(b.windows))
	copy(out, b.windows)
	return out, nil
}

func (b *fakeBackend) Apply(hwnd uintptr, text string, color Color, st Style) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.marks[hwnd] = Mark{HWND: hwnd, Text: text, Color: color, Style: st}
	return nil
}

func (b *fakeBackend) UpdateAll(st Style) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, m := range b.marks {
		m.Style = st
		b.marks[k] = m
	}
}

func (b *fakeBackend) Reset(hwnd uintptr) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.marks, hwnd)
	return nil
}

func (b *fakeBackend) ResetAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.marks = make(map[uintptr]Mark)
}

func (b *fakeBackend) Marks() []Mark {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Mark, 0, len(b.marks))
	for _, m := range b.marks {
		out = append(out, m)
	}
	return out
}

func (b *fakeBackend) Caps() Caps {
	return Caps{DWMColor: true, OSBuild: 22631}
}

func (b *fakeBackend) SetOnGone(fn func(uintptr)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onGone = fn
}

func (b *fakeBackend) Close() {
	b.ResetAll()
}

// SimulateGone lets tests/demo remove a window.
func (b *fakeBackend) SimulateGone(hwnd uintptr) {
	b.mu.Lock()
	delete(b.marks, hwnd)
	for i, w := range b.windows {
		if w.HWND == hwnd {
			b.windows = append(b.windows[:i], b.windows[i+1:]...)
			break
		}
	}
	fn := b.onGone
	b.mu.Unlock()
	if fn != nil {
		time.AfterFunc(time.Millisecond, func() { fn(hwnd) })
	}
}
