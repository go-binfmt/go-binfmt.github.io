// Copyright (c) the go-binfmt authors.
// SPDX-License-Identifier: BSD-3-Clause

package playground

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/go-binfmt/fwimg"
	"github.com/go-widgets/mvvm"
)

// The bounds on what a visitor can make the page do. The file never leaves the
// browser; these keep a hostile one from exhausting its memory: an input over
// MaxInput is refused unread, a decoded image over MaxDecoded (data plus
// bookkeeping, and the flat image's whole span, gaps included) is refused by the
// library before anything is allocated.
const (
	MaxInput   = 8 << 20
	MaxDecoded = 16 << 20
)

// OutputNames are the conversion targets in Output order.
var OutputNames = []string{"Intel HEX", "Motorola S-record", "UF2", "Raw binary (gaps filled)"}

// Output indexes.
const (
	OutIHEX = iota
	OutSREC
	OutUF2
	OutBinary
)

// Span groups pick a cell colour in the map: the segments of an image alternate
// between the first two, a fill region of a flat binary has its own.
const (
	GroupA = iota
	GroupB
	GroupFill
)

// Span is one occupied range of an address space, in the view-model's own
// terms: the View turns it into a toolkit range. The view-model imports no
// widget.
type Span struct {
	Start, Size uint64
	Label       string
	Group       int
}

// Status is the verify state of a row of the FIT tree.
type Status int

const (
	StatusNone Status = iota
	StatusOK
	StatusBad
)

// Row is one line of the FIT tree: Depth 0 is the root, and a row is a child of
// the nearest row above it with a smaller Depth.
type Row struct {
	Depth  int
	Text   string
	Status Status
}

// ViewModel holds every piece of the playground's state as go-widgets/mvvm
// observables and derives the maps, the tree and the texts from the input
// file. It references no widget; scene.go binds the widgets to it.
type ViewModel struct {
	// What the visitor chooses.
	Sample *mvvm.Observable[int]
	Output *mvvm.Observable[int]
	Fill   *mvvm.Observable[string] // the byte a flat binary fills gaps with

	// Derived, input side: written by process alone.
	InputTitle  *mvvm.Observable[string]
	InputDetail *mvvm.Observable[string]
	InputSpans  *mvvm.ObservableList[Span]
	FitTitle    *mvvm.Observable[string]
	FitRows     *mvvm.ObservableList[Row]
	Problem     *mvvm.Observable[string] // why the input was refused, or ""

	// Derived, output side: written by convert alone.
	OutputTitle  *mvvm.Observable[string]
	OutputDetail *mvvm.Observable[string]
	OutputSpans  *mvvm.ObservableList[Span]

	// Commands.
	OpenFile *mvvm.Command
	Download *mvvm.Command

	// PickFile opens the browser's file chooser; Save hands a produced file to
	// the browser to download. The host installs both; nil does nothing.
	PickFile func()
	Save     func(name string, data []byte)

	name    string
	input   []byte
	im      *fwimg.Image
	layout  *fwimg.Layout
	output  []byte
	outName string
}

// NewViewModel builds the view-model on the first sample and computes it.
func NewViewModel() *ViewModel {
	vm := &ViewModel{
		Sample: mvvm.NewObservable(0),
		Output: mvvm.NewObservable(OutIHEX),
		Fill:   mvvm.NewObservable("0xFF"),

		InputTitle:  mvvm.NewObservable(""),
		InputDetail: mvvm.NewObservable(""),
		InputSpans:  mvvm.NewObservableList[Span](),
		FitTitle:    mvvm.NewObservable(""),
		FitRows:     mvvm.NewObservableList[Row](),
		Problem:     mvvm.NewObservable(""),

		OutputTitle:  mvvm.NewObservable(""),
		OutputDetail: mvvm.NewObservable(""),
		OutputSpans:  mvvm.NewObservableList[Span](),
	}
	vm.OpenFile = mvvm.NewCommand(func() {
		if vm.PickFile != nil {
			vm.PickFile()
		}
	}, nil)
	vm.Download = mvvm.NewCommand(func() {
		if vm.Save != nil && vm.output != nil {
			vm.Save(vm.outName, vm.output)
		}
	}, func() bool { return vm.output != nil })
	vm.Sample.SubscribeChanged(vm.loadSample)
	vm.Output.SubscribeChanged(vm.convert)
	vm.Fill.SubscribeChanged(vm.convert)
	vm.loadSample()
	return vm
}

func (vm *ViewModel) loadSample() {
	i := vm.Sample.Get()
	if i < 0 || i >= len(SampleNames) {
		i = 0
	}
	name, data := sample(i)
	vm.name, vm.input = name, data
	vm.process()
}

// LoadFile makes a file the visitor chose or dropped the input. An input over
// MaxInput is refused without being read.
func (vm *ViewModel) LoadFile(name string, data []byte) {
	vm.name, vm.input = name, data
	vm.process()
}

// Reject refuses a file of n bytes by its size alone, so the host never has to
// copy a file over MaxInput into the view-model to have it refused.
func (vm *ViewModel) Reject(name string, n int) {
	vm.name, vm.input = name, nil
	vm.clear()
	vm.tooBig(n)
}

func (vm *ViewModel) tooBig(n int) {
	vm.fail(fmt.Errorf("%d bytes is over the %s this page reads; the file was not read", n, human(MaxInput)))
}

// Name is the file name of the current input.
func (vm *ViewModel) Name() string { return vm.name }

// human is a byte count as a person reads it.
func human(n uint64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// addr is an address, padded to 8 digits while it fits 32 bits.
func addr(a uint64) string {
	if a < 1<<32 {
		return fmt.Sprintf("0x%08x", a)
	}
	return fmt.Sprintf("0x%x", a)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// clear empties everything process derives, and the conversion with it.
func (vm *ViewModel) clear() {
	vm.im, vm.layout = nil, nil
	vm.InputTitle.Set("")
	vm.InputDetail.Set("")
	vm.InputSpans.Clear()
	vm.FitTitle.Set("")
	vm.FitRows.Clear()
	vm.Problem.Set("")
	vm.convert()
}

// fail shows why the input was refused.
func (vm *ViewModel) fail(err error) {
	vm.InputTitle.Set(vm.name + " — refused")
	vm.Problem.Set(err.Error())
}

var formatLabels = map[string]string{
	fwimg.FormatELF: "ELF", fwimg.FormatIHEX: "Intel HEX", fwimg.FormatSREC: "S-record",
	fwimg.FormatUF2: "UF2", fwimg.FormatUImage: "U-Boot uImage", fwimg.FormatFIT: "FIT",
}

// process reads the input, shows its map, and converts it.
func (vm *ViewModel) process() {
	vm.clear()
	data := vm.input
	if len(data) > MaxInput {
		vm.tooBig(len(data))
		return
	}
	if len(data) == 0 {
		vm.fail(fmt.Errorf("the file is empty"))
		return
	}
	format := fwimg.Detect(data)
	dec := fwimg.DecodeOptions{MaxSize: MaxDecoded}
	var (
		im  *fwimg.Image
		err error
	)
	switch format {
	case fwimg.FormatELF:
		im, err = fwimg.ELFImage(data, fwimg.FlattenOptions{MaxSize: MaxDecoded})
		vm.layout = fwimg.ELFLayout(data, false)
	case fwimg.FormatIHEX:
		im, err = fwimg.DecodeIHEX(data, dec)
	case fwimg.FormatSREC:
		im, err = fwimg.DecodeSREC(data, dec)
	case fwimg.FormatUF2:
		im, err = fwimg.DecodeUF2(data, dec)
	case fwimg.FormatUImage:
		im, err = fwimg.UImageImageOpts(data, dec)
	case fwimg.FormatFIT:
		vm.showFIT(data)
		return
	case "":
		err = fmt.Errorf("not a firmware image: the first bytes are none of ELF, Intel HEX, S-record, UF2, uImage or FIT")
	default:
		err = fmt.Errorf("%s files are not shown here: their data width is not in the file", format)
	}
	if err != nil {
		vm.fail(err)
		return
	}
	vm.im = im
	vm.describe(format)
	vm.convert()
}

// segmentSpans are the segments of im as map spans, alternating two colours.
func segmentSpans(im *fwimg.Image) []Span {
	spans := make([]Span, len(im.Segments))
	for i, s := range im.Segments {
		spans[i] = Span{Start: s.Addr, Size: uint64(len(s.Data)), Label: human(uint64(len(s.Data))), Group: i % 2}
	}
	return spans
}

func (vm *ViewModel) describe(format string) {
	im := vm.im
	for _, s := range segmentSpans(im) {
		vm.InputSpans.Append(s)
	}
	vm.InputTitle.Set(fmt.Sprintf("%s — %s, %s, %s of data", vm.name, formatLabels[format],
		plural(len(im.Segments), "segment", "segments"), human(im.Len())))
	var b strings.Builder
	for i, s := range im.Segments {
		fmt.Fprintf(&b, "segment %d  %s..%s  %d bytes", i, addr(s.Addr), addr(s.End()), len(s.Data))
		if vm.layout != nil {
			if d := vm.layout.Describe(s.Addr, s.End()); d != "" {
				b.WriteString("  " + d)
			}
		}
		b.WriteByte('\n')
		if i+1 < len(im.Segments) {
			next := im.Segments[i+1].Addr
			if next > s.End() {
				fmt.Fprintf(&b, "  gap       %s..%s  %d bytes\n", addr(s.End()), addr(next), next-s.End())
			}
		}
	}
	if im.HasEntry {
		fmt.Fprintf(&b, "entry %s\n", addr(im.Entry))
	}
	if im.Len() > 0 {
		fmt.Fprintf(&b, "flat image: %d bytes, %d of them fill\n", im.Span(), im.Span()-im.Len())
	}
	if vm.layout != nil {
		if e := im.ExplainGap(vm.layout); e != "" {
			b.WriteString(e + "\n")
		}
	}
	vm.InputDetail.Set(b.String())
}

// parseFill reads the fill byte: 0xFF, 255, 0377.
func parseFill(s string) (byte, error) {
	v, err := strconv.ParseUint(strings.TrimSpace(s), 0, 8)
	if err != nil {
		return 0, fmt.Errorf("fill byte %q is not a number from 0 to 255", strings.TrimSpace(s))
	}
	return byte(v), nil
}

// stem is the file name without its extension.
func stem(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	return name
}

// convert writes the image in the chosen format, reads the result back, and
// shows what the output holds.
func (vm *ViewModel) convert() {
	vm.output, vm.outName = nil, ""
	vm.OutputTitle.Set("")
	vm.OutputDetail.Set("")
	vm.OutputSpans.Clear()
	defer vm.Download.RaiseCanExecuteChanged()
	im := vm.im
	if im == nil {
		return
	}
	fill, err := parseFill(vm.Fill.Get())
	if err != nil {
		vm.OutputTitle.Set(err.Error())
		return
	}
	var (
		out []byte
		ext string
	)
	choice := vm.Output.Get()
	switch choice {
	case OutIHEX:
		out, err = fwimg.EncodeIHEX(im, 16)
		ext = "hex"
	case OutSREC:
		out, err = fwimg.EncodeSREC(im, stem(vm.name), 32)
		ext = "srec"
	case OutUF2:
		out, err = fwimg.EncodeUF2(im, fwimg.UF2Options{Family: im.Family})
		ext = "uf2"
	default:
		choice = OutBinary
		out, _, err = im.Flat(fill, MaxDecoded)
		ext = "bin"
	}
	if err != nil {
		vm.OutputTitle.Set("cannot write " + OutputNames[choice] + ": " + err.Error())
		return
	}
	vm.output, vm.outName = out, stem(vm.name)+"."+ext
	if choice == OutBinary {
		vm.showFlat(out, fill)
		return
	}
	vm.showText(choice, out)
}

// showFlat lists a flat binary: the data runs and the fill regions between them,
// at file offsets from the image's lowest address.
func (vm *ViewModel) showFlat(out []byte, fill byte) {
	im := vm.im
	base := im.Base()
	var b strings.Builder
	fillBytes := uint64(0)
	for i, s := range im.Segments {
		off := s.Addr - base
		if i > 0 {
			prev := im.Segments[i-1].End() - base
			if off > prev {
				n := off - prev
				fillBytes += n
				vm.OutputSpans.Append(Span{Start: prev, Size: n, Label: fmt.Sprintf("fill 0x%02X", fill), Group: GroupFill})
				fmt.Fprintf(&b, "offset 0x%06x  %d bytes  fill 0x%02X\n", prev, n, fill)
			}
		}
		vm.OutputSpans.Append(Span{Start: off, Size: uint64(len(s.Data)), Label: human(uint64(len(s.Data))), Group: i % 2})
		fmt.Fprintf(&b, "offset 0x%06x  %d bytes  data from %s\n", off, len(s.Data), addr(s.Addr))
	}
	vm.OutputTitle.Set(fmt.Sprintf("%s — raw binary, %s (%s of data, %s of fill), file offsets from %s",
		vm.outName, human(uint64(len(out))), human(im.Len()), human(fillBytes), addr(base)))
	vm.OutputDetail.Set(b.String())
}

// showText reads a text or UF2 output back with the library's own decoder and
// compares it with the input: what the map shows is what was written.
func (vm *ViewModel) showText(choice int, out []byte) {
	dec := fwimg.DecodeOptions{MaxSize: MaxDecoded}
	var (
		back *fwimg.Image
		err  error
	)
	switch choice {
	case OutIHEX:
		back, err = fwimg.DecodeIHEX(out, dec)
	case OutSREC:
		back, err = fwimg.DecodeSREC(out, dec)
	default:
		back, err = fwimg.DecodeUF2(out, dec)
	}
	verdict := "read back: identical to the input"
	if err == nil {
		err = fwimg.CompareImages(vm.im, back)
	}
	if err != nil {
		verdict = "read back: DIFFERENT — " + err.Error()
	}
	if back != nil {
		for _, s := range segmentSpans(back) {
			vm.OutputSpans.Append(s)
		}
	}
	vm.OutputTitle.Set(fmt.Sprintf("%s — %s, %s", vm.outName, OutputNames[choice], human(uint64(len(out)))))
	var b strings.Builder
	switch choice {
	case OutUF2:
		fmt.Fprintf(&b, "%s of 512 bytes, 256 bytes of payload each\n", plural(len(out)/512, "block", "blocks"))
	default:
		fmt.Fprintf(&b, "%s of text\n", plural(strings.Count(string(out), "\n"), "record", "records"))
	}
	b.WriteString(verdict + "\n")
	vm.OutputDetail.Set(b.String())
}

// showFIT lists a FIT: its images with where they load, every hash with its
// verify status, and the configurations that pick images.
func (vm *ViewModel) showFIT(data []byte) {
	f, err := fwimg.ParseFIT(data)
	if err != nil {
		vm.fail(err)
		return
	}
	row := func(depth int, st Status, format string, args ...any) {
		vm.FitRows.Append(Row{Depth: depth, Text: fmt.Sprintf(format, args...), Status: st})
	}
	row(0, StatusNone, "FIT %q — %s, %s", f.Description, plural(len(f.Images), "image", "images"),
		plural(len(f.Configs), "configuration", "configurations"))
	bad, total := 0, 0
	row(1, StatusNone, "images")
	for i := range f.Images {
		im := &f.Images[i]
		row(2, StatusNone, "%s — %s %s %s, %s", im.Name, im.Type, im.Arch, im.Comp, human(im.StoredSize()))
		if im.HasLoad {
			row(3, StatusNone, "load %s", addr(im.Load))
			vm.InputSpans.Append(Span{Start: im.Load, Size: im.StoredSize(), Label: im.Name, Group: i})
		}
		if im.HasEntry {
			row(3, StatusNone, "entry %s", addr(im.Entry))
		}
		for _, h := range im.Hashes {
			total++
			one := &fwimg.FIT{Images: []fwimg.FITImage{{Name: im.Name, Data: im.Data, Size: im.Size, Hashes: []fwimg.FITHash{h}}}}
			st, word := StatusOK, "OK"
			if one.Verify(fwimg.FITVerifyOptions{AllowSignatures: true}) != nil {
				st, word = StatusBad, "MISMATCH"
				bad++
			}
			row(3, st, "%s %s %s  [%s]", h.Name, h.Algo, shortHex(h.Value), word)
		}
	}
	row(1, StatusNone, "configurations")
	for _, c := range f.Configs {
		row(2, StatusNone, "%s%s", c.Name, map[bool]string{true: " (default)"}[c.Name == f.Default])
		for _, r := range c.Refs {
			row(3, StatusNone, "%s = %s", r.Prop, strings.Join(r.Names, ", "))
		}
	}
	vm.InputTitle.Set(fmt.Sprintf("%s — FIT, load addresses of its %s", vm.name, plural(len(f.Images), "image", "images")))
	if bad == 0 {
		vm.FitTitle.Set(fmt.Sprintf("verify: all %s match their data", plural(total, "hash", "hashes")))
	} else {
		vm.FitTitle.Set(fmt.Sprintf("verify: %d of %d hashes DIFFER from their data", bad, total))
	}
	vm.InputDetail.Set(f.Listing())
	vm.OutputTitle.Set("a FIT is shown, not converted: pick an ELF, HEX, S-record, UF2 or uImage to convert")
}

// shortHex is the first 8 bytes of a digest in hex, with an ellipsis when cut.
func shortHex(v []byte) string {
	if len(v) > 8 {
		return hex.EncodeToString(v[:8]) + "…"
	}
	return hex.EncodeToString(v)
}
