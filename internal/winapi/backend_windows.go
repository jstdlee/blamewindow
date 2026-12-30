//go:build windows

package winapi

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"
)

const (
	dwmwaBorderColor        = 34
	dwmwaVisibleFrameBorder = 37
	dwmwaCloaked            = 14

	dwmColorDefault = 0xFFFFFFFF
	dwmColorNone    = 0xFFFFFFFE

	gwlExStyle    = -20
	wsExToolWin   = 0x00000080
	swpNoActivate = 0x0010
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")

	procEnumWindows              = user32.NewProc("EnumWindows")
	procIsWindow                 = user32.NewProc("IsWindow")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procIsIconic                 = user32.NewProc("IsIconic")
	procGetWindowTextLengthW     = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
	procGetWindowRect            = user32.NewProc("GetWindowRect")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowLongPtrW        = user32.NewProc("GetWindowLongPtrW")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
	procShowWindow               = user32.NewProc("ShowWindow")

	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
	procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")
)

type rect struct {
	Left, Top, Right, Bottom int32
}

type mark struct {
	info      WindowInfo
	text      string
	color     Color
	style     Style
	overlay   *mygo.Window
	shown     bool
	lastX     int
	lastY     int
	lastW     int
	lastH     int
	blinkOn   bool
	nextBlink time.Time
}

type windowsBackend struct {
	mu     sync.Mutex
	marks  map[uintptr]*mark
	onGone func(uintptr)
	stop   chan struct{}
	once   sync.Once
}

var enumMu sync.Mutex
var enumPID uint32
var enumOut []WindowInfo

var enumCallback = windows.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
	if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
		return 1
	}
	var pid uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == enumPID {
		return 1
	}
	exIdx := gwlExStyle
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(exIdx))
	if ex&wsExToolWin != 0 {
		return 1
	}
	var cloaked uint32
	hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked))
	if int32(hr) >= 0 && cloaked != 0 {
		return 1
	}
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return 1
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	title := windows.UTF16ToString(buf)
	if strings.TrimSpace(title) == "" {
		return 1
	}
	classBuf := make([]uint16, 256)
	cn, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&classBuf[0])), uintptr(len(classBuf)))
	class := windows.UTF16ToString(classBuf[:cn])
	var r rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if r.Right-r.Left <= 0 || r.Bottom-r.Top <= 0 {
		return 1
	}
	enumOut = append(enumOut, WindowInfo{HWND: hwnd, Class: class, Title: title})
	return 1
})

func platformBackend() Backend {
	b := &windowsBackend{marks: make(map[uintptr]*mark), stop: make(chan struct{})}
	go b.loop()
	return b
}

func (b *windowsBackend) ListWindows() ([]WindowInfo, error) {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumOut = nil
	enumPID = uint32(os.Getpid())
	procEnumWindows.Call(enumCallback, 0)
	out := append([]WindowInfo(nil), enumOut...)
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
	})
	return out, nil
}

func (b *windowsBackend) Caps() Caps {
	_, _, build := windows.RtlGetNtVersionNumbers()
	build &= 0xFFFF
	return Caps{DWMColor: build >= 22000, OSBuild: build}
}

func (b *windowsBackend) Apply(hwnd uintptr, text string, color Color, st Style) error {
	if !b.Caps().DWMColor {
		return ErrDwmUnsupported
	}
	if !IsWindow(hwnd) {
		return ErrWindowGone
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	m, ok := b.marks[hwnd]
	if !ok {
		title := windowTitle(hwnd)
		class := windowClass(hwnd)
		m = &mark{info: WindowInfo{HWND: hwnd, Title: title, Class: class}, blinkOn: true}
		b.marks[hwnd] = m
	}
	m.text = text
	m.color = color
	m.style = normalizeStyle(st)
	if err := setBorder(hwnd, m.color, true); err != nil {
		if !ok {
			delete(b.marks, hwnd)
		}
		return err
	}
	// Restart the blink phase for the new color.
	m.nextBlink = time.Now().Add(halfPeriod(m.style.BlinkHz))
	b.rebuildOverlayLocked(m)
	return nil
}

func (b *windowsBackend) UpdateAll(st Style) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, m := range b.marks {
		m.style = normalizeStyle(st)
		b.rebuildOverlayLocked(m)
	}
}

func (b *windowsBackend) Reset(hwnd uintptr) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, ok := b.marks[hwnd]
	if !ok {
		return nil
	}
	if m.overlay != nil {
		m.overlay.Destroy()
	}
	delete(b.marks, hwnd)
	if IsWindow(hwnd) {
		_ = setBorderDefault(hwnd)
	}
	return nil
}

func (b *windowsBackend) ResetAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for hwnd, m := range b.marks {
		if m.overlay != nil {
			m.overlay.Destroy()
		}
		if IsWindow(hwnd) {
			_ = setBorderDefault(hwnd)
		}
		delete(b.marks, hwnd)
	}
}

func (b *windowsBackend) Marks() []Mark {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Mark, 0, len(b.marks))
	for _, m := range b.marks {
		out = append(out, Mark{HWND: m.info.HWND, Text: m.text, Color: m.color, Style: m.style})
	}
	return out
}

func (b *windowsBackend) SetOnGone(fn func(uintptr)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onGone = fn
}

func (b *windowsBackend) Close() {
	b.ResetAll()
	b.once.Do(func() { close(b.stop) })
}

func (b *windowsBackend) rebuildOverlayLocked(m *mark) {
	if m.overlay != nil {
		m.overlay.Destroy()
		m.overlay = nil
		m.shown = false
	}
	if strings.TrimSpace(m.text) == "" {
		return
	}
	w, h := overlaySize(m.text, m.style)
	text := m.text
	hexColor := fmt.Sprintf("#%02X%02X%02X", m.color[0], m.color[1], m.color[2])
	size := float32(m.style.TextSize)
	weight := s.Regular
	if m.style.Bold {
		weight = s.Bold
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:             "BlameWindow Alert",
		Width:             w,
		Height:            h,
		Frameless:         true,
		Transparent:       true,
		AlwaysOnTop:       true,
		SkipTaskbar:       true,
		IgnoreMouseEvents: true,
		DisableFocus:      true,
		DisableShadow:     true,
		DisableResize:     true,
		CornerRadius:      10,
		Content: ui.View(func() {
			ui.Row().Style(
				s.Width(s.Fill), s.Height(s.Fill),
				s.Background(s.Hex("#1C1C1E")),
				s.Padding(7, 11), s.Gap(8), s.Align(s.Center),
			).Children(func() {
				ui.Box().Style(s.Width(4), s.Height(s.Fill), s.Radius(2), s.Background(s.Hex(hexColor)))
				ui.Text(text).Style(
					s.FontSize(size), s.FontWeight(weight),
					s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true),
				)
			})
		}),
	})
	opacity := float64(100-m.style.Transparency) / 100
	if opacity < 0.1 {
		opacity = 0.1
	}
	win.SetOpacity(opacity)
	win.Hide()
	m.overlay = win
	m.shown = false
	m.lastX, m.lastY, m.lastW, m.lastH = -1, -1, -1, -1
}

func (b *windowsBackend) loop() {
	t := time.NewTicker(33 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-b.stop:
			return
		case now := <-t.C:
			b.tick(now)
		}
	}
}

func (b *windowsBackend) tick(now time.Time) {
	b.mu.Lock()
	var gone []uintptr
	fg, _, _ := procGetForegroundWindow.Call()
	for hwnd, m := range b.marks {
		if v, _, _ := procIsWindow.Call(hwnd); v == 0 {
			if m.overlay != nil {
				m.overlay.Destroy()
			}
			delete(b.marks, hwnd)
			gone = append(gone, hwnd)
			continue
		}
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		iconic, _, _ := procIsIconic.Call(hwnd)
		if vis == 0 || iconic != 0 || fg != hwnd {
			b.hideLocked(m)
			continue
		}
		// Blink the DWM border.
		if m.style.BlinkHz > 0 && !now.Before(m.nextBlink) {
			m.blinkOn = !m.blinkOn
			if m.blinkOn {
				_ = setBorder(hwnd, m.color, true)
			} else {
				_ = setBorder(hwnd, m.color, false)
			}
			m.nextBlink = now.Add(halfPeriod(m.style.BlinkHz))
		}
		if m.overlay == nil {
			continue
		}
		var r rect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		if r.Right <= r.Left || r.Bottom <= r.Top {
			b.hideLocked(m)
			continue
		}
		scale := 1.0
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi > 0 {
			scale = float64(dpi) / 96.0
		}
		x := float64(r.Left) / scale
		y := float64(r.Top) / scale
		tw := float64(r.Right-r.Left) / scale
		ow, oh := overlaySize(m.text, m.style)
		var nx float64
		switch m.style.Position {
		case "top-left":
			nx = x + 10
		case "top-right":
			nx = x + tw - float64(ow) - 10
		default:
			nx = x + (tw-float64(ow))/2
		}
		ny := y - float64(oh) - 4
		if ny < 4 {
			ny = y + 8
		}
		ix, iy := int(nx), int(ny)
		if !m.shown {
			m.overlay.ShowInactive()
			m.shown = true
		}
		if ix != m.lastX || iy != m.lastY || ow != m.lastW || oh != m.lastH {
			m.overlay.SetBounds(mygo.Rectangle{X: ix, Y: iy, Width: ow, Height: oh})
			m.lastX, m.lastY, m.lastW, m.lastH = ix, iy, ow, oh
		}
	}
	cb := b.onGone
	b.mu.Unlock()
	if cb != nil {
		for _, hwnd := range gone {
			cb(hwnd)
		}
	}
}

func (b *windowsBackend) hideLocked(m *mark) {
	if m.overlay != nil && m.shown {
		m.overlay.Hide()
		m.shown = false
	}
}

func setBorder(hwnd uintptr, c Color, on bool) error {
	value := uint32(dwmColorNone)
	if on {
		value = uint32(c[0]) | uint32(c[1])<<8 | uint32(c[2])<<16
	}
	hr, _, _ := procDwmSetWindowAttribute.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
	if int32(hr) < 0 {
		if hr == uintptr(0x80070057) || hr == uintptr(0x80070005) {
			return ErrDwmUnsupported
		}
		return ErrAccessDenied
	}
	if on {
		thick := uint32(3)
		procDwmSetWindowAttribute.Call(hwnd, dwmwaVisibleFrameBorder, uintptr(unsafe.Pointer(&thick)), unsafe.Sizeof(thick))
	}
	return nil
}

func setBorderDefault(hwnd uintptr) error {
	value := uint32(dwmColorDefault)
	hr, _, _ := procDwmSetWindowAttribute.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
	thick := uint32(1)
	procDwmSetWindowAttribute.Call(hwnd, dwmwaVisibleFrameBorder, uintptr(unsafe.Pointer(&thick)), unsafe.Sizeof(thick))
	if int32(hr) < 0 {
		return ErrAccessDenied
	}
	return nil
}

func IsWindow(hwnd uintptr) bool {
	v, _, _ := procIsWindow.Call(hwnd)
	return v != 0
}

func windowTitle(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf)
}

func windowClass(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

// keep syscall imported for older Windows builds where unsafe.Sizeof is needed.
var _ = syscall.Errno(0)
