// Copyright (c) the go-binfmt authors.
// SPDX-License-Identifier: BSD-3-Clause

package playground

import (
	"strings"
	"testing"

	"github.com/go-widgets/toolkit"
)

func newScene(t *testing.T) (*ViewModel, *Scene) {
	t.Helper()
	SetupText(1)
	vm := NewViewModel()
	return vm, NewScene(vm, 1200, 800)
}

func centre(r toolkit.Rect) (int, int) { return r.X + r.W/2, r.Y + r.H/2 }

func click(s *Scene, name string) {
	x, y := centre(s.Rects()[name])
	s.Click(x, y)
	s.Release(x, y)
}

func TestSetupTextIgnoresBadScale(t *testing.T) {
	SetupText(0)
	if toolkit.MetricScale() != 1 {
		t.Fatalf("scale %v", toolkit.MetricScale())
	}
	SetupText(2)
	if toolkit.MetricScale() != 2 {
		t.Fatalf("scale %v", toolkit.MetricScale())
	}
	SetupText(1)
}

func TestDrawPaintsBothThemes(t *testing.T) {
	_, s := newScene(t)
	buf := make([]byte, 1200*800*4)
	var sums [2]int
	for i, p := range []Palette{LightPalette, DarkPalette} {
		s.SetPalette(p)
		if !s.AnimationStep(0) {
			t.Fatal("a theme change asked for no repaint")
		}
		s.Draw(buf)
		if s.AnimationStep(0) {
			t.Fatal("still dirty after a draw")
		}
		if buf[0] != p.Background.R || buf[3] != 0xff {
			t.Fatalf("background %v", buf[:4])
		}
		for _, b := range buf {
			sums[i] += int(b)
		}
	}
	if sums[0] == sums[1] {
		t.Fatal("light and dark drew the same pixels")
	}
	if s.Theme().Accent != DarkPalette.Accent {
		t.Fatal("Theme")
	}
}

func TestMapShowsTheSegments(t *testing.T) {
	vm, s := newScene(t)
	if len(s.inMap.Spans) != 3 || len(s.outMap.Spans) != 3 {
		t.Fatalf("in %d out %d spans", len(s.inMap.Spans), len(s.outMap.Spans))
	}
	vm.Sample.Set(4)
	if len(s.inMap.Spans) != 3 || !strings.Contains(s.fitTree.Text().Get(), "[OK]") {
		t.Fatalf("FIT: %d spans, tree %q", len(s.inMap.Spans), s.fitTree.Text().Get())
	}
	vm.Sample.Set(5)
	if !strings.Contains(s.fitTree.Text().Get(), "[MISMATCH]") {
		t.Fatal("a corrupted FIT shows no mismatch")
	}
	if !s.dirty {
		t.Fatal("binding did not invalidate")
	}
}

func TestPickingASampleWithTheMouse(t *testing.T) {
	vm, s := newScene(t)
	buf := make([]byte, 1200*800*4)
	click(s, "sample")
	s.Draw(buf)
	p, ok := s.Rects()["popover"]
	if !ok {
		t.Fatal("the sample list did not open")
	}
	rows := len(SampleNames)
	y := p.Y + p.H*(2*3+1)/(2*rows) // the fourth row's centre
	s.Click(p.X+p.W/2, y)
	s.Release(p.X+p.W/2, y)
	if vm.Sample.Get() != 3 {
		t.Fatalf("picked sample %d, want 3", vm.Sample.Get())
	}
}

func TestButtonsRunTheirCommands(t *testing.T) {
	vm, s := newScene(t)
	picked, saved := 0, ""
	vm.PickFile = func() { picked++ }
	vm.Save = func(name string, _ []byte) { saved = name }
	click(s, "open")
	click(s, "download")
	if picked != 1 || saved != "firmware.hex" {
		t.Fatalf("picked %d saved %q", picked, saved)
	}
	vm.LoadFile("bad.bin", []byte("nope"))
	buf := make([]byte, 1200*800*4)
	s.Draw(buf) // a disabled Download paints too
}

func TestTypingTheFill(t *testing.T) {
	vm, s := newScene(t)
	click(s, "fill")
	for range 4 {
		s.KeyDown("Backspace")
	}
	for _, c := range "0x7E" {
		s.Char(string(c))
	}
	if vm.Fill.Get() != "0x7E" {
		t.Fatalf("fill %q", vm.Fill.Get())
	}
	if !s.Paste("1\nignored") {
		t.Fatal("paste refused")
	}
	if s.Paste("") {
		t.Fatal("empty paste claimed to change something")
	}
	if s.KeyDown("v") {
		t.Fatal("a shortcut letter must be left to the browser")
	}
}

func TestPointerAndWheel(t *testing.T) {
	_, s := newScene(t)
	x, y := centre(s.Rects()["inDetail"])
	if s.Release(x, y) {
		t.Fatal("a release with no press")
	}
	s.Move(x, y)
	s.Click(x, y)
	s.Move(x+3, y+3) // a drag
	if !s.Release(x, y) {
		t.Fatal("release after a press")
	}
	s.Scroll(x, y, 0, 3)
	if s.Context(x, y) {
		t.Fatal("no context menu")
	}
	click(s, "inMap") // a display-only widget takes a click
	click(s, "outMap")
}

func TestResizeRelaysOut(t *testing.T) {
	_, s := newScene(t)
	w, h := s.Resize(400, 900)
	gw, gh := s.Size()
	if w != 400 || h != 900 || gw != 400 || gh != 900 {
		t.Fatalf("size %dx%d / %dx%d", w, h, gw, gh)
	}
	if r := s.Rects()["inMap"]; r.W <= 0 || r.X+r.W > 400 {
		t.Fatalf("map %+v does not fit a phone width", r)
	}
	s.Resize(0, 0)
	if w, h := s.Size(); w != 1 || h != 1 {
		t.Fatalf("size %dx%d", w, h)
	}
}

func TestDeepestWithoutAChildUnderThePoint(t *testing.T) {
	_, s := newScene(t)
	if w, _ := deepest(s.body, -50, -50); w != toolkit.Widget(s.body) {
		t.Fatalf("got %T", w)
	}
	if w, _ := deepest(s.body, 5000, 5000); w != toolkit.Widget(s.body) {
		t.Fatalf("got %T", w)
	}
}

// recorder stands in for the widget under a press, keeping what it is sent.
type recorder struct {
	toolkit.Widget
	got []toolkit.Event
}

func (r *recorder) OnEvent(e toolkit.Event) { r.got = append(r.got, e) }

func TestADragGoesToThePressedWidgetOnly(t *testing.T) {
	_, s := newScene(t)
	r := &recorder{}
	s.pressed, s.pressedBounds = r, toolkit.Rect{X: 10, Y: 20, W: 50, H: 50}
	s.Move(15, 27)
	if len(r.got) != 1 || r.got[0].Kind != toolkit.EventMouseDrag || r.got[0].X != 5 || r.got[0].Y != 7 {
		t.Fatalf("drag not delivered relative to the pressed widget: %+v", r.got)
	}
	if !s.Release(30, 40) || s.pressed != nil {
		t.Fatal("release must end the press")
	}
	if len(r.got) != 2 || r.got[1].Kind != toolkit.EventMouseUp || r.got[1].X != 20 || r.got[1].Y != 20 {
		t.Fatalf("mouse-up not delivered relative to the pressed widget: %+v", r.got)
	}
	s.Move(15, 27) // nothing pressed now: hover, not a drag to the old widget
	if len(r.got) != 2 {
		t.Fatalf("a hover reached the released widget: %+v", r.got)
	}
}

func TestAPressCapturesTheLeafUnderThePointer(t *testing.T) {
	_, s := newScene(t)
	x, y := centre(s.Rects()["inDetail"])
	s.Click(x, y)
	if s.pressed == nil || s.pressed == toolkit.Widget(s.body) {
		t.Fatalf("pressed %T, want the leaf under the pointer", s.pressed)
	}
	if s.pressedBounds != s.pressed.Bounds() || !s.pressedBounds.Contains(x, y) {
		t.Fatalf("bounds %+v do not belong to the pressed widget", s.pressedBounds)
	}
}

func TestRenderRows(t *testing.T) {
	got := RenderRows([]Row{{0, "root", StatusNone}, {1, "a", StatusNone}, {2, "b", StatusOK}})
	if got != "root\n  - a\n    - b\n" {
		t.Fatalf("%q", got)
	}
}
