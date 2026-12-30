package winapi

import (
	"errors"
	"time"
)

var (
	ErrDwmUnsupported = errors.New("当前 Windows 版本不支持 DWM 窗口边框着色（需要 Windows 11 22000+）")
	ErrAccessDenied   = errors.New("无法修改该窗口（可能是管理员窗口或受保护窗口）")
	ErrWindowGone     = errors.New("目标窗口已关闭")
)

// WindowInfo is one top-level window shown in the list.
type WindowInfo struct {
	HWND  uintptr
	Class string
	Title string
}

// Color is an RGB triple (0-255).
type Color [3]uint8

// Style holds the per-mark visual settings.
type Style struct {
	TextSize     int
	Bold         bool
	Transparency int // 0-90 (%)
	BlinkHz      float64
	Position     string // top-left | top-middle | top-right
}

// Mark is a window currently marked by BlameWindow.
type Mark struct {
	HWND  uintptr
	Text  string
	Color Color
	Style Style
}

// Caps reports platform capabilities.
type Caps struct {
	DWMColor bool
	OSBuild  uint32
}

func New() Backend { return platformBackend() }

// Backend applies borders and alert overlays to other windows.
type Backend interface {
	ListWindows() ([]WindowInfo, error)
	Apply(hwnd uintptr, text string, color Color, st Style) error
	UpdateAll(st Style)
	Reset(hwnd uintptr) error
	ResetAll()
	Marks() []Mark
	Caps() Caps
	SetOnGone(fn func(hwnd uintptr))
	Close()
}

func DefaultStyle() Style {
	return Style{TextSize: 16, Bold: true, Transparency: 15, BlinkHz: BlinkHzDefault(), Position: "top-middle"}
}

func BlinkHzDefault() float64 { return 1.0 }

// IsValidPosition reports whether p is one of the three supported positions.
func IsValidPosition(p string) bool {
	return p == "top-left" || p == "top-middle" || p == "top-right"
}

func normalizeStyle(st Style) Style {
	if st.TextSize < 8 {
		st.TextSize = 8
	}
	if st.TextSize > 24 {
		st.TextSize = 24
	}
	if st.Transparency < 0 {
		st.Transparency = 0
	}
	if st.Transparency > 90 {
		st.Transparency = 90
	}
	if st.BlinkHz < 0 {
		st.BlinkHz = 0
	}
	if st.BlinkHz > 5 {
		st.BlinkHz = 5
	}
	if !IsValidPosition(st.Position) {
		st.Position = "top-middle"
	}
	return st
}

func halfPeriod(hz float64) time.Duration {
	if hz <= 0 {
		return time.Hour
	}
	d := time.Duration(float64(time.Second) / (2 * hz))
	if d < 50*time.Millisecond {
		d = 50 * time.Millisecond
	}
	return d
}

func overlaySize(text string, st Style) (int, int) {
	size := float64(st.TextSize)
	textW := 0.0
	for _, r := range text {
		if r < 128 {
			textW += size * 0.58
		} else {
			textW += size * 1.0
		}
	}
	if st.Bold {
		textW *= 1.04
	}
	const padX, padY, accentW, gap = 11.0, 7.0, 4.0, 8.0
	w := int(padX*2 + accentW + gap + textW + 6)
	if w < 64 {
		w = 64
	}
	if w > 560 {
		w = 560
	}
	h := int(size*1.5 + padY*2)
	if h < 28 {
		h = 28
	}
	return w, h
}
