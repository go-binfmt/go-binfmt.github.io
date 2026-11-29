// Copyright (c) the go-binfmt authors.
// SPDX-License-Identifier: BSD-3-Clause

//go:build js && wasm

// Command playground-wasm is the browser shell of the fwimg playground. It
// holds no logic: it sizes the toolkit to the screen's pixel ratio, publishes
// the hooks the host page calls (the theme's colours, a dropped or chosen
// file, a paste, a debug probe), gives the view-model the two things only a
// browser can do (open the file chooser, save a download), and hands the scene
// to go-widgets/webcanvas. Everything else is in the tagless playground
// package. A file never leaves the page: it is read into memory here and
// parsed by the fwimg library in this same wasm instance.
package main

import (
	"strconv"
	"strings"
	"syscall/js"

	playground "github.com/go-binfmt/go-binfmt.github.io/playground"
	"github.com/go-widgets/toolkit"
	"github.com/go-widgets/webcanvas"
)

const canvasID = "binfmt-canvas"

func main() {
	dpr := 1.0
	if r := js.Global().Get("devicePixelRatio"); r.Type() == js.TypeNumber && r.Float() > 0 {
		dpr = r.Float()
	}
	playground.SetupText(dpr)

	vm := playground.NewViewModel()
	// The host page owns the file chooser and the download; the view-model only
	// asks for them.
	vm.PickFile = func() { js.Global().Call("binfmtPickFile") }
	vm.Save = func(name string, data []byte) {
		arr := js.Global().Get("Uint8Array").New(len(data))
		js.CopyBytesToJS(arr, data)
		js.Global().Call("binfmtSave", name, arr)
	}
	canvas := js.Global().Get("document").Call("getElementById", canvasID)
	w, h := 1200, 800
	if canvas.Truthy() {
		w, h = canvas.Get("clientWidth").Int(), canvas.Get("clientHeight").Int()
	}
	scene := playground.NewScene(vm, max(int(float64(w)*dpr), 1), max(int(float64(h)*dpr), 1))

	// binfmtSetPalette({bg, surface, ink, line, border, accent}) recolours the
	// canvas from the page's CSS custom properties.
	js.Global().Set("binfmtSetPalette", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 1 {
			p := playground.LightPalette
			for key, dst := range map[string]*toolkit.RGBA{
				"bg": &p.Background, "surface": &p.Surface, "ink": &p.Ink,
				"line": &p.Line, "border": &p.Border, "accent": &p.Accent,
			} {
				if c, ok := parseColor(args[0].Get(key)); ok {
					*dst = c
				}
			}
			scene.SetPalette(p)
		}
		return nil
	}))
	// binfmtLoadFile(name, Uint8Array) makes a dropped or chosen file the input.
	// The page checks the size before it reads the file; the view-model checks
	// it again.
	js.Global().Set("binfmtLoadFile", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 2 || args[0].Type() != js.TypeString {
			return false
		}
		n := args[1].Get("length").Int()
		if n > playground.MaxInput {
			vm.Reject(args[0].String(), n)
			return true
		}
		data := make([]byte, n)
		js.CopyBytesToGo(data, args[1])
		vm.LoadFile(args[0].String(), data)
		return true
	}))
	// binfmtPaste(text) inserts clipboard text into the focused field.
	js.Global().Set("binfmtPaste", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 1 && args[0].Type() == js.TypeString {
			return scene.Paste(args[0].String())
		}
		return false
	}))
	// binfmtDebug() returns what a test harness asserts on: the control
	// rectangles in CSS pixels, and the derived text and spans the view-model
	// shows.
	js.Global().Set("binfmtDebug", js.FuncOf(func(js.Value, []js.Value) any {
		rects := map[string]any{}
		for name, r := range scene.Rects() {
			rects[name] = []any{float64(r.X) / dpr, float64(r.Y) / dpr, float64(r.W) / dpr, float64(r.H) / dpr}
		}
		spans := func(l []playground.Span) []any {
			out := make([]any, len(l))
			for i, s := range l {
				out[i] = map[string]any{"start": float64(s.Start), "size": float64(s.Size), "label": s.Label, "group": s.Group}
			}
			return out
		}
		return map[string]any{
			"rects":        rects,
			"name":         vm.Name(),
			"sample":       vm.Sample.Get(),
			"output":       vm.Output.Get(),
			"inputTitle":   vm.InputTitle.Get(),
			"inputDetail":  vm.InputDetail.Get(),
			"inputSpans":   spans(vm.InputSpans.Slice()),
			"fitTitle":     vm.FitTitle.Get(),
			"fitTree":      playground.RenderRows(vm.FitRows.Slice()),
			"problem":      vm.Problem.Get(),
			"outputTitle":  vm.OutputTitle.Get(),
			"outputDetail": vm.OutputDetail.Get(),
			"outputSpans":  spans(vm.OutputSpans.Slice()),
			"canDownload":  vm.Download.CanExecute(),
		}
	}))
	js.Global().Set("binfmtPlaygroundReady", true)
	webcanvas.Run(canvasID, scene)
}

// parseColor reads "#rrggbb", "#rgb" or "rgb(r, g, b)" — what
// getComputedStyle returns for a custom property holding a colour.
func parseColor(v js.Value) (toolkit.RGBA, bool) {
	if v.Type() != js.TypeString {
		return toolkit.RGBA{}, false
	}
	s := strings.TrimSpace(v.String())
	if strings.HasPrefix(s, "#") {
		h := s[1:]
		if len(h) == 3 {
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		if len(h) != 6 {
			return toolkit.RGBA{}, false
		}
		n, err := strconv.ParseUint(h, 16, 32)
		if err != nil {
			return toolkit.RGBA{}, false
		}
		return toolkit.RGB(uint8(n>>16), uint8(n>>8), uint8(n)), true
	}
	if i := strings.IndexByte(s, '('); i >= 0 && strings.HasSuffix(s, ")") {
		f := strings.FieldsFunc(s[i+1:len(s)-1], func(r rune) bool { return r == ',' || r == ' ' || r == '/' })
		if len(f) < 3 {
			return toolkit.RGBA{}, false
		}
		var c [3]uint8
		for k := range 3 {
			x, err := strconv.ParseFloat(f[k], 64)
			if err != nil {
				return toolkit.RGBA{}, false
			}
			c[k] = uint8(min(max(x, 0), 255))
		}
		return toolkit.RGB(c[0], c[1], c[2]), true
	}
	return toolkit.RGBA{}, false
}
