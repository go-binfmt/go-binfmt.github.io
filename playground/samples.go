// Copyright (c) the go-binfmt authors.
// SPDX-License-Identifier: BSD-3-Clause

package playground

import (
	"bytes"
	"encoding/binary"

	"github.com/go-binfmt/fwimg"
)

// SampleNames are the bundled inputs in Sample order. Every one is generated
// here, by the fwimg library's own encoders, so nothing binary is committed and
// the playground has no download to wait for.
var SampleNames = []string{
	"ELF: Cortex-M firmware, 3 segments",
	"Intel HEX: bootloader + app + calibration",
	"S-record: ROM with a start address",
	"UF2: RP2040 image, 2 segments",
	"FIT: kernel, dtb, ramdisk (hashes good)",
	"FIT: one bit flipped in the kernel",
}

// sample is one bundled input: a file name and its bytes.
func sample(i int) (string, []byte) {
	switch i {
	case 0:
		return "firmware.elf", sampleELF()
	case 1:
		return "bootloader.hex", sampleIHEX()
	case 2:
		return "rom.srec", sampleSREC()
	case 3:
		return "app.uf2", sampleUF2()
	case 4:
		return "boot.itb", sampleFIT(false)
	default:
		return "boot-bad.itb", sampleFIT(true)
	}
}

// noise is n deterministic bytes that differ from one seed to the next, so two
// segments never hold the same data.
func noise(seed uint32, n int) []byte {
	out := make([]byte, n)
	x := seed*2654435761 + 1
	for i := range out {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		out[i] = byte(x)
	}
	return out
}

type elfSeg struct {
	addr  uint32
	data  []byte
	flags uint32
}

// buildELF32 writes a minimal little-endian 32-bit ARM executable with one
// PT_LOAD segment per elfSeg, and no section headers.
func buildELF32(entry uint32, segs []elfSeg) []byte {
	const ehsize, phsize = 52, 32
	off := uint32(ehsize + phsize*len(segs))
	var b bytes.Buffer
	le := binary.LittleEndian
	hdr := make([]byte, ehsize)
	copy(hdr, "\x7fELF\x01\x01\x01")
	le.PutUint16(hdr[16:], 2)  // ET_EXEC
	le.PutUint16(hdr[18:], 40) // EM_ARM
	le.PutUint32(hdr[20:], 1)
	le.PutUint32(hdr[24:], entry)
	le.PutUint32(hdr[28:], ehsize) // e_phoff
	le.PutUint32(hdr[36:], 0x05000200)
	le.PutUint16(hdr[40:], ehsize)
	le.PutUint16(hdr[42:], phsize)
	le.PutUint16(hdr[44:], uint16(len(segs)))
	le.PutUint16(hdr[46:], 40) // e_shentsize
	b.Write(hdr)
	offs := make([]uint32, len(segs))
	for i, s := range segs {
		offs[i] = off
		off += uint32(len(s.data))
	}
	for i, s := range segs {
		ph := make([]byte, phsize)
		le.PutUint32(ph[0:], 1) // PT_LOAD
		le.PutUint32(ph[4:], offs[i])
		le.PutUint32(ph[8:], s.addr)
		le.PutUint32(ph[12:], s.addr)
		le.PutUint32(ph[16:], uint32(len(s.data)))
		le.PutUint32(ph[20:], uint32(len(s.data)))
		le.PutUint32(ph[24:], s.flags)
		le.PutUint32(ph[28:], 4)
		b.Write(ph)
	}
	for _, s := range segs {
		b.Write(s.data)
	}
	return b.Bytes()
}

func sampleELF() []byte {
	return buildELF32(0x08000101, []elfSeg{
		{0x08000000, noise(1, 6<<10), 5}, // vector table and .text
		{0x08002000, noise(2, 2<<10), 4}, // .rodata
		{0x0800F000, noise(3, 1<<10), 6}, // .data, loaded from flash
	})
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func sampleIHEX() []byte {
	im := &fwimg.Image{Segments: []fwimg.Segment{
		{Addr: 0x0000, Data: noise(4, 2<<10)},   // bootloader
		{Addr: 0x4000, Data: noise(5, 8<<10)},   // application
		{Addr: 0x0001F800, Data: noise(6, 512)}, // calibration, past 64 KiB
	}}
	return must(fwimg.EncodeIHEX(im, 16))
}

func sampleSREC() []byte {
	im := &fwimg.Image{
		Segments: []fwimg.Segment{
			{Addr: 0x0000, Data: noise(7, 4<<10)},
			{Addr: 0x8000, Data: noise(8, 1<<10)},
		},
		Name: "ROM",
	}
	return must(fwimg.EncodeSREC(im, "ROM", 32))
}

func sampleUF2() []byte {
	im := &fwimg.Image{Segments: []fwimg.Segment{
		{Addr: 0x10000000, Data: noise(9, 4<<10)},
		{Addr: 0x10010000, Data: noise(10, 2<<10)},
	}}
	return must(fwimg.EncodeUF2(im, fwimg.UF2Options{Family: 0xe48bff56}))
}

func sampleFIT(corrupt bool) []byte {
	kernel := noise(11, 2<<10)
	blob := must(fwimg.WriteFIT(fwimg.FITOptions{
		Description:  "Sample boot image",
		AddressCells: 1,
		Images: []fwimg.FITImage{
			{
				Name: "kernel-1", Description: "Sample kernel", Type: "kernel", Arch: "arm", OS: "linux", Comp: "none",
				Data: kernel, Load: 0x80080000, Entry: 0x80080000, HasLoad: true, HasEntry: true,
				Hashes: []fwimg.FITHash{{Name: "hash-1", Algo: "crc32"}, {Name: "hash-2", Algo: "sha256"}},
			},
			{
				Name: "fdt-1", Description: "Sample device tree", Type: "flat_dt", Arch: "arm", Comp: "none",
				Data: noise(12, 512), Load: 0x83000000, HasLoad: true,
				Hashes: []fwimg.FITHash{{Name: "hash-1", Algo: "sha256"}},
			},
			{
				Name: "ramdisk-1", Description: "Sample initramfs", Type: "ramdisk", Arch: "arm", OS: "linux", Comp: "none",
				Data: noise(13, 1<<10), Load: 0x84000000, HasLoad: true,
				Hashes: []fwimg.FITHash{{Name: "hash-1", Algo: "crc32"}},
			},
		},
		Configs: []fwimg.FITConfig{{
			Name: "conf-1", Description: "Boot the sample",
			Refs: []fwimg.FITRef{
				{Prop: "kernel", Names: []string{"kernel-1"}},
				{Prop: "fdt", Names: []string{"fdt-1"}},
				{Prop: "ramdisk", Names: []string{"ramdisk-1"}},
			},
		}},
		Default: "conf-1",
	}))
	if corrupt {
		// One flipped bit in the kernel's stored bytes: both of its hashes now
		// disagree with the data, the other two images still match.
		if i := bytes.Index(blob, kernel[:16]); i >= 0 {
			blob[i+3] ^= 0x10
		}
	}
	return blob
}
