package winapi

import (
	"testing"
	"time"
)

func TestNormalizeStyle(t *testing.T) {
	st := normalizeStyle(Style{TextSize: 100, Transparency: 200, BlinkHz: 99, Position: "bogus"})
	if st.TextSize != 24 || st.Transparency != 90 || st.BlinkHz != 5 || st.Position != "top-middle" {
		t.Fatalf("clamped = %+v", st)
	}
	st = normalizeStyle(Style{TextSize: 1, Transparency: -5, BlinkHz: -1, Position: "top-left"})
	if st.TextSize != 8 || st.Transparency != 0 || st.BlinkHz != 0 || st.Position != "top-left" {
		t.Fatalf("clamped low = %+v", st)
	}
}

func TestHalfPeriod(t *testing.T) {
	if got := halfPeriod(1); got != 500*time.Millisecond {
		t.Fatalf("1Hz half = %v", got)
	}
	if got := halfPeriod(5); got != 100*time.Millisecond {
		t.Fatalf("5Hz half = %v", got)
	}
	if got := halfPeriod(0); got != time.Hour {
		t.Fatalf("0Hz half = %v", got)
	}
	if got := halfPeriod(50); got != 50*time.Millisecond {
		t.Fatalf("50Hz clamp = %v", got)
	}
}

func TestOverlaySize(t *testing.T) {
	w, h := overlaySize("PRODUCTION", Style{TextSize: 16, Bold: true})
	if w < 64 || w > 560 || h < 28 {
		t.Fatalf("size = %dx%d", w, h)
	}
	wide, _ := overlaySize("这是一个非常非常长的生产环境警告文字，用来测试宽度上限", Style{TextSize: 24, Bold: true})
	if wide > 560 {
		t.Fatalf("wide = %d", wide)
	}
	small, _ := overlaySize("", Style{TextSize: 8})
	if small < 64 {
		t.Fatalf("small = %d", small)
	}
}

func TestFakeBackendLifecycle(t *testing.T) {
	b := NewFake()
	ws, err := b.ListWindows()
	if err != nil || len(ws) < 3 {
		t.Fatalf("windows=%v err=%v", ws, err)
	}
	if !b.Caps().DWMColor {
		t.Fatal("fake backend should support DWM color")
	}
	st := DefaultStyle()
	if err := b.Apply(ws[0].HWND, "PROD", Color{255, 0, 0}, st); err != nil {
		t.Fatal(err)
	}
	marks := b.Marks()
	if len(marks) != 1 || marks[0].Text != "PROD" {
		t.Fatalf("marks=%+v", marks)
	}
	st2 := st
	st2.TextSize = 20
	b.UpdateAll(st2)
	if got := b.Marks()[0].Style.TextSize; got != 20 {
		t.Fatalf("style text size=%d", got)
	}
	if err := b.Reset(ws[0].HWND); err != nil || len(b.Marks()) != 0 {
		t.Fatalf("reset err=%v marks=%d", err, len(b.Marks()))
	}
	_ = b.Apply(ws[0].HWND, "A", Color{0, 255, 0}, st)
	b.ResetAll()
	if len(b.Marks()) != 0 {
		t.Fatal("reset all failed")
	}
}

func TestFakeBackendGoneCallback(t *testing.T) {
	b := NewFake()
	fb, ok := b.(interface{ SimulateGone(uintptr) })
	if !ok {
		t.Fatal("fake backend should support SimulateGone")
	}
	ws, _ := b.ListWindows()
	_ = b.Apply(ws[0].HWND, "X", Color{255, 0, 0}, DefaultStyle())
	done := make(chan uintptr, 1)
	b.SetOnGone(func(h uintptr) { done <- h })
	fb.SimulateGone(ws[0].HWND)
	select {
	case h := <-done:
		if h != ws[0].HWND {
			t.Fatalf("gone hwnd=%x", h)
		}
	case <-time.After(time.Second):
		t.Fatal("gone callback not fired")
	}
}
