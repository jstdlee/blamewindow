package main

import (
	"image/png"
	"os"
	"testing"

	"blamewindow/internal/winapi"
	"github.com/egoist/mygo/plugins/render"
)

func TestPreviewStill(t *testing.T) {
	out := os.Getenv("BLAMEWINDOW_SHOT")
	if out == "" {
		t.Skip("set BLAMEWINDOW_SHOT=/path.png to render")
	}
	backend := winapi.NewFake()
	a := newApp(backend)
	a.windows.Set([]winapi.WindowInfo{
		{HWND: 0x101, Class: "ConsoleWindowClass", Title: "PROD-01 — ssh deploy@10.0.1.12"},
		{HWND: 0x102, Class: "ConsoleWindowClass", Title: "STAGING — ssh deploy@10.0.2.20"},
		{HWND: 0x103, Class: "CASCADIA_HOSTING_WINDOW_CLASS", Title: "PowerShell 7 — logs"},
		{HWND: 0x105, Class: "Chrome_WidgetWin_1", Title: "Grafana — Production overview"},
	})
	a.marks.Set([]winapi.Mark{{HWND: 0x101, Text: "PRODUCTION · 不要重启", Color: winapi.Color{0xFF, 0x45, 0x3A}, Style: winapi.DefaultStyle()}})
	a.selected.Set("101")
	a.alertText.Set("PRODUCTION · 不要重启")
	a.colorIndex.Set(0)
	comp := render.Composition{Width: 1040, Height: 700, Frames: 1, Scale: 1, View: func(f render.Frame) { a.view() }}
	img, err := render.Still(comp, 0, render.Options{Renderer: render.CPU})
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
}
