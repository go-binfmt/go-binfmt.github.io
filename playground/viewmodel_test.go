// Copyright (c) the go-binfmt authors.
// SPDX-License-Identifier: BSD-3-Clause

package playground

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"strings"
	"testing"

	"github.com/go-binfmt/fwimg"
)

// uimage builds a legacy U-Boot image around payload.
func uimage(payload []byte, load uint32) []byte {
	h := make([]byte, 64)
	be := binary.BigEndian
	be.PutUint32(h[0:], 0x27051956)
	be.PutUint32(h[12:], uint32(len(payload)))
	be.PutUint32(h[16:], load)
	be.PutUint32(h[20:], load)
	be.PutUint32(h[24:], crc32.ChecksumIEEE(payload))
	h[28], h[29], h[30], h[31] = 5, 2, 2, 0 // linux, arm, kernel, none
	copy(h[32:], "tiny")
	be.PutUint32(h[4:], crc32.ChecksumIEEE(h))
	return append(h, payload...)
}

func TestSamplesDecode(t *testing.T) {
	want := []struct {
		format   string
		segments int
	}{
		{fwimg.FormatELF, 3}, {fwimg.FormatIHEX, 3}, {fwimg.FormatSREC, 2},
		{fwimg.FormatUF2, 2}, {fwimg.FormatFIT, 0}, {fwimg.FormatFIT, 0},
	}
	if len(want) != len(SampleNames) {
		t.Fatalf("%d samples, %d expectations", len(SampleNames), len(want))
	}
	vm := NewViewModel()
	for i, w := range want {
		vm.Sample.Set(i)
		name, data := sample(i)
		if got := fwimg.Detect(data); got != w.format {
			t.Errorf("%s: detected %q, want %q", name, got, w.format)
		}
		if vm.Name() != name || vm.Problem.Get() != "" {
			t.Errorf("%s: name %q problem %q", name, vm.Name(), vm.Problem.Get())
		}
		if got := vm.InputSpans.Len(); w.format != fwimg.FormatFIT && got != w.segments {
			t.Errorf("%s: %d spans, want %d", name, got, w.segments)
		}
		if vm.InputTitle.Get() == "" || vm.InputDetail.Get() == "" {
			t.Errorf("%s: empty title or detail", name)
		}
	}
}

func TestSampleOutOfRange(t *testing.T) {
	vm := NewViewModel()
	vm.Sample.Set(99)
	if vm.Name() != "firmware.elf" {
		t.Fatalf("an unknown sample loaded %q", vm.Name())
	}
}

func TestELFShowsGaps(t *testing.T) {
	vm := NewViewModel()
	d := vm.InputDetail.Get()
	for _, want := range []string{"segment 0  0x08000000..0x08001800", "gap ", "entry 0x08000101", "flat image"} {
		if !strings.Contains(d, want) {
			t.Errorf("detail lacks %q:\n%s", want, d)
		}
	}
}

func TestEveryConversionReadsBackIdentical(t *testing.T) {
	vm := NewViewModel()
	for i := range 4 {
		vm.Sample.Set(i)
		for o := range OutputNames {
			vm.Output.Set(o)
			if !vm.Download.CanExecute() {
				t.Fatalf("sample %d output %d: nothing to download: %s", i, o, vm.OutputTitle.Get())
			}
			if i == 0 && o == OutUF2 {
				// UF2 has no entry point: the read-back check says so.
				if !strings.Contains(vm.OutputDetail.Get(), "DIFFERENT") || !strings.Contains(vm.OutputDetail.Get(), "0x8000101") {
					t.Errorf("ELF to UF2 hid the lost entry point: %s", vm.OutputDetail.Get())
				}
			} else if o != OutBinary && !strings.Contains(vm.OutputDetail.Get(), "identical to the input") {
				t.Errorf("sample %d output %d: %s", i, o, vm.OutputDetail.Get())
			}
			if vm.OutputSpans.Len() < 2 {
				t.Errorf("sample %d output %d: %d spans", i, o, vm.OutputSpans.Len())
			}
		}
	}
}

func TestBinaryFillsGaps(t *testing.T) {
	vm := NewViewModel()
	vm.Output.Set(OutBinary)
	vm.Fill.Set("0x00")
	if !strings.Contains(vm.OutputDetail.Get(), "fill 0x00") {
		t.Fatalf("no fill region: %s", vm.OutputDetail.Get())
	}
	var saved []byte
	var name string
	vm.Save = func(n string, d []byte) { name, saved = n, d }
	vm.Download.Execute()
	_, data := sample(0)
	im, _ := fwimg.ELFImage(data, fwimg.FlattenOptions{})
	flat, _, _ := im.Flat(0, 0)
	if name != "firmware.bin" || !bytes.Equal(saved, flat) {
		t.Fatalf("saved %q, %d bytes; want firmware.bin, %d bytes", name, len(saved), len(flat))
	}
	if fills := vm.OutputSpans.Slice(); fills[1].Group != GroupFill || fills[1].Label != "fill 0x00" {
		t.Fatalf("spans %+v", fills)
	}
}

func TestBinaryRefusesAHugeGap(t *testing.T) {
	vm := NewViewModel()
	vm.Output.Set(OutBinary)
	vm.LoadFile("far.hex", must(fwimg.EncodeIHEX(&fwimg.Image{Segments: []fwimg.Segment{
		{Addr: 0, Data: []byte{1}}, {Addr: 0xF0000000, Data: []byte{2}},
	}}, 16)))
	if vm.Problem.Get() != "" || vm.InputSpans.Len() != 2 {
		t.Fatalf("the input itself is fine: %q", vm.Problem.Get())
	}
	if vm.Download.CanExecute() || !strings.Contains(vm.OutputTitle.Get(), "cannot write Raw binary") {
		t.Fatalf("a 3.75 GiB flat image was offered: %q", vm.OutputTitle.Get())
	}
}

func TestBadFill(t *testing.T) {
	vm := NewViewModel()
	vm.Fill.Set("banana")
	if vm.Download.CanExecute() || !strings.Contains(vm.OutputTitle.Get(), "banana") {
		t.Fatalf("a bad fill was accepted: %q", vm.OutputTitle.Get())
	}
	vm.Fill.Set("256")
	if vm.Download.CanExecute() {
		t.Fatal("256 is not a byte")
	}
	vm.Fill.Set("7")
	if !vm.Download.CanExecute() {
		t.Fatal("7 is a byte")
	}
}

func TestRefusals(t *testing.T) {
	vm := NewViewModel()
	for _, c := range []struct {
		name string
		data []byte
		want string
	}{
		{"empty.bin", nil, "empty"},
		{"junk.bin", []byte("hello, world"), "not a firmware image"},
		{"huge.bin", make([]byte, MaxInput+1), "was not read"},
		{"mem.vmem", []byte("@00000000 01 02 03\n"), "data width"},
		{"bad.itb", []byte{0xd0, 0x0d, 0xfe, 0xed, 0, 0, 0, 0}, ""},
		{"trunc.elf", []byte("\x7fELF\x01\x01\x01\x00"), ""},
	} {
		vm.LoadFile(c.name, c.data)
		got := vm.Problem.Get()
		if got == "" || !strings.Contains(got, c.want) || !strings.Contains(vm.InputTitle.Get(), "refused") {
			t.Errorf("%s: problem %q title %q, want %q", c.name, got, vm.InputTitle.Get(), c.want)
		}
		if vm.Download.CanExecute() || vm.InputSpans.Len() != 0 {
			t.Errorf("%s: a refused file left output behind", c.name)
		}
	}
	vm.LoadFile("ok.hex", must(fwimg.EncodeIHEX(&fwimg.Image{Segments: []fwimg.Segment{{Data: []byte{1}}}}, 16)))
	if vm.Problem.Get() != "" {
		t.Fatalf("problem not cleared: %q", vm.Problem.Get())
	}
}

func TestRejectBySizeAlone(t *testing.T) {
	vm := NewViewModel()
	vm.Reject("big.elf", 1<<30)
	if !strings.Contains(vm.Problem.Get(), "was not read") || vm.Name() != "big.elf" || vm.InputSpans.Len() != 0 {
		t.Fatalf("%q", vm.Problem.Get())
	}
}

func TestUImage(t *testing.T) {
	vm := NewViewModel()
	vm.LoadFile("kernel.uImage", uimage(noise(1, 300), 0x80008000))
	if vm.Problem.Get() != "" || vm.InputSpans.Len() != 1 || vm.InputSpans.At(0).Start != 0x80008000 {
		t.Fatalf("uImage: %q %v", vm.Problem.Get(), vm.InputSpans.Slice())
	}
	vm.Output.Set(OutSREC)
	if !vm.Download.CanExecute() {
		t.Fatal(vm.OutputTitle.Get())
	}
}

func TestFITVerifyStatuses(t *testing.T) {
	count := func(vm *ViewModel, st Status) int {
		n := 0
		for _, r := range vm.FitRows.Slice() {
			if r.Status == st {
				n++
			}
		}
		return n
	}
	vm := NewViewModel()
	vm.Sample.Set(4)
	if got := count(vm, StatusOK); got != 4 || count(vm, StatusBad) != 0 {
		t.Fatalf("good FIT: %d ok, %d bad\n%s", got, count(vm, StatusBad), RenderRows(vm.FitRows.Slice()))
	}
	if !strings.Contains(vm.FitTitle.Get(), "all 4 hashes match") {
		t.Fatal(vm.FitTitle.Get())
	}
	if vm.InputSpans.Len() != 3 {
		t.Fatalf("%d load spans", vm.InputSpans.Len())
	}
	if vm.Download.CanExecute() || !strings.Contains(vm.OutputTitle.Get(), "shown, not converted") {
		t.Fatalf("a FIT offers a download: %q", vm.OutputTitle.Get())
	}
	vm.Sample.Set(5)
	if count(vm, StatusBad) != 2 || count(vm, StatusOK) != 2 {
		t.Fatalf("bad FIT: %d ok, %d bad\n%s", count(vm, StatusOK), count(vm, StatusBad), RenderRows(vm.FitRows.Slice()))
	}
	if !strings.Contains(vm.FitTitle.Get(), "2 of 4 hashes DIFFER") {
		t.Fatal(vm.FitTitle.Get())
	}
	tree := RenderRows(vm.FitRows.Slice())
	for _, want := range []string{"FIT \"Sample boot image\"", "  - images", "kernel-1", "[MISMATCH]", "[OK]", "conf-1 (default)", "kernel = kernel-1"} {
		if !strings.Contains(tree, want) {
			t.Errorf("tree lacks %q:\n%s", want, tree)
		}
	}
	// A bare tree without a load address, an entry or a configuration.
	vm.LoadFile("bare.itb", must(fwimg.WriteFIT(fwimg.FITOptions{
		AddressCells: 1,
		Images:       []fwimg.FITImage{{Name: "a", Type: "kernel", Arch: "arm", Comp: "none", Data: []byte{1, 2, 3}}},
	})))
	if vm.Problem.Get() != "" || vm.InputSpans.Len() != 0 || !strings.Contains(vm.FitTitle.Get(), "all 0 hashes") {
		t.Fatalf("bare FIT: %q %q", vm.Problem.Get(), vm.FitTitle.Get())
	}
}

func TestHelpers(t *testing.T) {
	for n, want := range map[uint64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 3 << 19: "1.5 MiB"} {
		if got := human(n); got != want {
			t.Errorf("human(%d) = %q, want %q", n, got, want)
		}
	}
	if addr(0x1234) != "0x00001234" || addr(1<<32) != "0x100000000" {
		t.Error("addr")
	}
	if plural(1, "a", "b") != "1 a" || plural(2, "a", "b") != "2 b" {
		t.Error("plural")
	}
	if stem("x.tar.gz") != "x.tar" || stem("noext") != "noext" || stem(".hidden") != ".hidden" {
		t.Error("stem")
	}
	if shortHex([]byte{1, 2}) != "0102" || shortHex(make([]byte, 9)) != "0000000000000000…" {
		t.Error("shortHex")
	}
	if b, err := parseFill(" 0xff "); b != 0xff || err != nil {
		t.Error("parseFill")
	}
}

func TestSamplesAreDeterministic(t *testing.T) {
	for i := range SampleNames {
		_, a := sample(i)
		_, b := sample(i)
		if !bytes.Equal(a, b) {
			t.Errorf("sample %d differs between two builds", i)
		}
	}
}

func TestMustPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("must swallowed an error")
		}
	}()
	must(0, bytes.ErrTooLarge)
}

func TestPickAndSaveHooksOptional(t *testing.T) {
	vm := NewViewModel()
	vm.OpenFile.Execute() // no host hook: nothing happens
	vm.Download.Execute()
	called := false
	vm.PickFile = func() { called = true }
	vm.OpenFile.Execute()
	if !called {
		t.Fatal("PickFile not called")
	}
}
