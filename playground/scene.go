// Copyright (c) the go-binfmt authors.
// SPDX-License-Identifier: BSD-3-Clause

package playground

import (
	"strings"

	"github.com/go-opentype/fonts/jetbrainsmono"
	"github.com/go-widgets/mvvm"
	"github.com/go-widgets/mvvmtk"
	"github.com/go-widgets/painter"
	"github.com/go-widgets/toolkit"
)

// baseFontPx is the logical text size; SetupText multiplies it by the device
// pixel ratio.
const baseFontPx = 14

// SetupText installs the toolkit's metric scale and an anti-aliased face at
// that scale. The wasm shell calls it with window.devicePixelRatio BEFORE
// NewScene, so every metric the layout reads is already scaled: one logical
// pixel is one CSS pixel, drawn at device resolution.
func SetupText(scale float64) {
	if scale <= 0 {
		scale = 1
	}
	toolkit.SetMetricScale(scale)
	_ = toolkit.UseOpenTypeTextSize(baseFontPx)
}

// monoTTF is the face of the detail panes.
var monoTTF = jetbrainsmono.TTF

// Palette is the handful of colours the page's stylesheet defines; the host
// reads them from the CSS custom properties, so the canvas wears exactly the
// landing's light or dark theme and its brand accent.
type Palette struct {
	Background, Surface, Ink, Line, Border, Accent toolkit.RGBA
}

// LightPalette and DarkPalette are the fallback for a host that passes none,
// and what the native tests draw with.
var (
	LightPalette = Palette{
		Background: toolkit.RGB(0xff, 0xff, 0xff), Surface: toolkit.RGB(0xf7, 0xf8, 0xfb),
		Ink: toolkit.RGB(0x0f, 0x11, 0x15), Line: toolkit.RGB(0xe7, 0xe9, 0xee),
		Border: toolkit.RGB(0xcf, 0xd4, 0xdd), Accent: toolkit.RGB(0x1d, 0x4e, 0xd8),
	}
	DarkPalette = Palette{
		Background: toolkit.RGB(0x0b, 0x0e, 0x14), Surface: toolkit.RGB(0x14, 0x1a, 0x24),
		Ink: toolkit.RGB(0xe6, 0xed, 0xf3), Line: toolkit.RGB(0x23, 0x2a, 0x36),
		Border: toolkit.RGB(0x3a, 0x45, 0x56), Accent: toolkit.RGB(0x7d, 0xa7, 0xff),
	}
)

// Theme is the toolkit theme the palette paints with.
func (p Palette) Theme() *toolkit.Theme {
	return &toolkit.Theme{
		Background: p.Background, Surface: p.Surface, SurfaceAlt: p.Line,
		OnBackground: p.Ink, OnSurface: p.Ink, Accent: p.Accent, Border: p.Border,
	}
}

// Scene is the View: the toolkit widget tree, bound to a ViewModel, and the
// small amount of host bookkeeping a canvas application needs (the size, the
// pointer capture, a repaint flag). It implements go-widgets/webcanvas's App,
// Resizer, Scroller and Animator, so the wasm shell is one webcanvas.Run call.
type Scene struct {
	vm    *ViewModel
	w, h  int
	theme *toolkit.Theme

	root *toolkit.PopoverHost
	body *toolkit.VBox

	// The controls.
	sample, output *toolkit.DropDown
	fill           *toolkit.Entry
	open, download *toolkit.Button

	// The results.
	inMap, outMap                          *toolkit.RangeMap
	inTitle, outTitle, fitTitle, problemLb *toolkit.Label
	inDetail, fitTree, outDetail           *toolkit.TextView

	// pressed is the widget a held button is dragging, and its bounds.
	pressed       toolkit.Widget
	pressedBounds toolkit.Rect

	dirty  bool
	unbind []func()
}

// row is the height of one control row, in logical pixels.
const row = 30

// NewScene builds the widget tree for a w×h device-pixel surface and binds it
// to vm. Call SetupText first.
func NewScene(vm *ViewModel, w, h int) *Scene {
	s := &Scene{vm: vm, w: w, h: h, theme: LightPalette.Theme()}
	inv := s.invalidate
	sc := toolkit.Scaled

	label := func(o *mvvm.Observable[string]) *toolkit.Label {
		l := toolkit.NewLabel(o.Get())
		l.Ellipsis = true
		s.unbind = append(s.unbind, mvvmtk.BindLabel(l, o, inv))
		return l
	}
	mono := func(o *mvvm.Observable[string]) *toolkit.TextView {
		tv := toolkit.NewTextView(o.Get())
		if f, err := toolkit.NewTrueTypeFont(monoTTF, sc(baseFontPx-1)); err == nil {
			tv.SetFont(f)
		}
		s.unbind = append(s.unbind, mvvmtk.BindTextView(tv, o, inv))
		return tv
	}
	heading := func(text string) *toolkit.Label {
		return toolkit.NewLabel(text).SetFontSize(sc(baseFontPx + 3))
	}
	caption := func(text string) *toolkit.Label {
		l := toolkit.NewLabel(text)
		l.Ellipsis = true
		return l
	}

	// --- the controls -----------------------------------------------------
	s.sample = toolkit.NewDropDown(SampleNames, vm.Sample.Get())
	s.unbind = append(s.unbind, mvvmtk.BindSelectedIndex(s.sample, vm.Sample, inv))
	s.output = toolkit.NewDropDown(OutputNames, vm.Output.Get())
	s.unbind = append(s.unbind, mvvmtk.BindSelectedIndex(s.output, vm.Output, inv))
	s.fill = toolkit.NewEntry(vm.Fill.Get())
	s.unbind = append(s.unbind, mvvmtk.BindEntryText(s.fill, vm.Fill, inv))
	s.open = toolkit.NewButton("Open a file…", nil)
	s.download = toolkit.NewButton("Download", nil)
	s.unbind = append(s.unbind,
		mvvmtk.BindCommand(s.open, vm.OpenFile, inv),
		mvvmtk.BindCommand(s.download, vm.Download, inv),
	)

	bar := toolkit.NewHBox()
	bar.Spacing = sc(6)
	bar.AddFixed(caption("input"), sc(40))
	bar.AddFlex(s.sample, 3)
	bar.AddFixed(s.open, s.open.PreferredWidth()+sc(8))
	bar.AddFixed(caption("output"), sc(50))
	bar.AddFlex(s.output, 2)
	bar.AddFixed(caption("fill"), sc(28))
	bar.AddFixed(s.fill, sc(70))
	bar.AddFixed(s.download, s.download.PreferredWidth()+sc(8))

	// --- the maps ---------------------------------------------------------
	s.inMap, s.outMap = toolkit.NewRangeMap(nil), toolkit.NewRangeMap(nil)
	s.unbind = append(s.unbind, bindSpans(s.inMap, vm.InputSpans, inv), bindSpans(s.outMap, vm.OutputSpans, inv))
	s.inTitle, s.outTitle = label(vm.InputTitle), label(vm.OutputTitle)
	s.fitTitle, s.problemLb = label(vm.FitTitle), label(vm.Problem)
	s.problemLb.Ink = toolkit.RGB(0xd9, 0x30, 0x25)

	// --- the details ------------------------------------------------------
	fitText := mvvm.NewObservable("")
	push := func() { fitText.Set(RenderRows(vm.FitRows.Slice())) }
	push()
	s.unbind = append(s.unbind, vm.FitRows.SubscribeChanged(push))
	s.inDetail, s.fitTree, s.outDetail = mono(vm.InputDetail), mono(fitText), mono(vm.OutputDetail)

	left := toolkit.NewVBox()
	left.Spacing = sc(4)
	left.AddFixed(heading("Input"), sc(row-4))
	left.AddFlex(s.inDetail, 1)
	mid := toolkit.NewVBox()
	mid.Spacing = sc(4)
	mid.AddFixed(heading("FIT tree"), sc(row-4))
	mid.AddFixed(s.fitTitle, sc(row-8))
	mid.AddFlex(s.fitTree, 1)
	right := toolkit.NewVBox()
	right.Spacing = sc(4)
	right.AddFixed(heading("Output"), sc(row-4))
	right.AddFlex(s.outDetail, 1)
	details := toolkit.NewHBox()
	details.Spacing = sc(12)
	details.AddFlex(left, 1)
	details.AddFlex(mid, 1)
	details.AddFlex(right, 1)

	s.body = toolkit.NewVBox()
	s.body.Spacing = sc(6)
	s.body.AddFixed(bar, sc(row))
	s.body.AddFixed(s.problemLb, sc(row-8))
	s.body.AddFixed(s.inTitle, sc(row-8))
	s.body.AddFixed(s.inMap, sc(96))
	s.body.AddFixed(s.outTitle, sc(row-8))
	s.body.AddFixed(s.outMap, sc(96))
	s.body.AddFlex(details, 1)
	s.root = toolkit.NewPopoverHost(s.body)
	s.layout()
	return s
}

// RenderRows is the FIT tree as indented text, one row per line.
func RenderRows(rows []Row) string {
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(strings.Repeat("  ", r.Depth))
		if r.Depth > 0 {
			b.WriteString("- ")
		}
		b.WriteString(r.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// bindSpans makes a range map show a view-model span list: every change to the
// list replaces the map's spans.
func bindSpans(m *toolkit.RangeMap, l *mvvm.ObservableList[Span], invalidate func()) func() {
	push := func() {
		spans := l.Slice()
		out := make([]toolkit.RangeSpan, len(spans))
		for i, sp := range spans {
			out[i] = toolkit.RangeSpan{Start: sp.Start, Size: sp.Size, Label: sp.Label, Group: sp.Group}
		}
		m.Spans = out
		invalidate()
	}
	push()
	return l.SubscribeChanged(push)
}

func (s *Scene) invalidate() { s.dirty = true }

// layout fits the tree to the surface, with a margin.
func (s *Scene) layout() {
	m := toolkit.Scaled(14)
	s.root.SetBounds(toolkit.Rect{W: s.w, H: s.h})
	s.body.SetBounds(toolkit.Rect{X: m, Y: m, W: s.w - 2*m, H: s.h - 2*m})
}

// SetPalette recolours the scene: the host calls it at start and whenever the
// page's theme flips.
func (s *Scene) SetPalette(p Palette) {
	s.theme = p.Theme()
	s.dirty = true
}

// Theme is the toolkit theme the scene is painted with.
func (s *Scene) Theme() *toolkit.Theme { return s.theme }

// Size is the surface size in device pixels.
func (s *Scene) Size() (int, int) { return s.w, s.h }

// Resize relays the scene out for a canvas of cw×ch CSS pixels, returning the
// device-pixel size it renders at (the CSS size times the metric scale).
func (s *Scene) Resize(cw, ch int) (int, int) {
	scale := toolkit.MetricScale()
	s.w, s.h = max(int(float64(cw)*scale+0.5), 1), max(int(float64(ch)*scale+0.5), 1)
	s.layout()
	return s.w, s.h
}

// Draw paints the whole surface into buf (RGBA, row-major).
func (s *Scene) Draw(buf []byte) {
	bg := s.theme.Background
	for i := 0; i+3 < len(buf); i += 4 {
		buf[i], buf[i+1], buf[i+2], buf[i+3] = bg.R, bg.G, bg.B, 0xff
	}
	s.root.Draw(painter.NewPixelPainter(buf, s.w, s.h), s.theme)
	s.dirty = false
}

// AnimationStep repaints when something outside an input event changed the
// scene — the theme, a load, a binding — and costs nothing otherwise.
func (s *Scene) AnimationStep(float64) bool { return s.dirty }

// Click is a primary-button press at device pixel (x, y).
func (s *Scene) Click(x, y int) bool {
	s.root.OnEvent(toolkit.Event{Kind: toolkit.EventClick, X: x, Y: y})
	s.pressed, s.pressedBounds = deepest(s.body, x, y)
	return true
}

// deepest is the leaf widget under (x, y), for drag capture.
func deepest(w toolkit.Widget, x, y int) (toolkit.Widget, toolkit.Rect) {
	type parent interface{ Children() []toolkit.Widget }
	for {
		p, ok := w.(parent)
		if !ok {
			return w, w.Bounds()
		}
		next := toolkit.Widget(nil)
		for _, c := range p.Children() {
			if c.Bounds().Contains(x, y) {
				next = c
				break
			}
		}
		if next == nil {
			return w, w.Bounds()
		}
		w = next
	}
}

// Move is pointer motion: a drag to the pressed widget, else hover.
func (s *Scene) Move(x, y int) bool {
	if s.pressed != nil {
		r := s.pressedBounds
		s.pressed.OnEvent(toolkit.Event{Kind: toolkit.EventMouseDrag, X: x - r.X, Y: y - r.Y})
		return true
	}
	s.root.OnEvent(toolkit.Event{Kind: toolkit.EventMouseMove, X: x, Y: y})
	return true
}

// Release ends a press.
func (s *Scene) Release(x, y int) bool {
	if s.pressed == nil {
		return false
	}
	r := s.pressedBounds
	s.pressed.OnEvent(toolkit.Event{Kind: toolkit.EventMouseUp, X: x - r.X, Y: y - r.Y})
	s.pressed = nil
	return true
}

// Context is a secondary click; the playground has no context menu.
func (s *Scene) Context(int, int) bool { return false }

// Char is typed text.
func (s *Scene) Char(ch string) bool {
	s.root.OnEvent(toolkit.Event{Kind: toolkit.EventChar, Code: ch})
	return true
}

// KeyDown is a named key. A single character here is a shortcut (the shell
// sends ⌘V as "v"): it is left to the browser.
func (s *Scene) KeyDown(code string) bool {
	if len([]rune(code)) == 1 {
		return false
	}
	s.root.OnEvent(toolkit.Event{Kind: toolkit.EventKeyDown, Code: code})
	return true
}

// Scroll is the wheel, in rows.
func (s *Scene) Scroll(x, y, _, dy int) bool {
	s.root.OnEvent(toolkit.Event{Kind: toolkit.EventScroll, X: x, Y: y, Delta: dy})
	return true
}

// Paste inserts the first line of clipboard text into the focused field.
func (s *Scene) Paste(text string) bool {
	line, _, _ := strings.Cut(text, "\n")
	for _, r := range line {
		s.root.OnEvent(toolkit.Event{Kind: toolkit.EventChar, Code: string(r)})
	}
	s.dirty = true
	return line != ""
}

// Rects names the on-screen rectangle of each control, in device pixels, for
// a test harness that drives the page with synthetic events.
func (s *Scene) Rects() map[string]toolkit.Rect {
	r := map[string]toolkit.Rect{
		"sample": s.sample.Bounds(), "output": s.output.Bounds(), "fill": s.fill.Bounds(),
		"open": s.open.Bounds(), "download": s.download.Bounds(),
		"inMap": s.inMap.Bounds(), "outMap": s.outMap.Bounds(),
		"inDetail": s.inDetail.Bounds(), "fitTree": s.fitTree.Bounds(), "outDetail": s.outDetail.Bounds(),
	}
	for _, p := range toolkit.PopoverOwners(s.root) {
		r["popover"] = p.PopoverBounds()
	}
	return r
}
