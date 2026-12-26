package main

import (
	"bytes"
	"io"
	"testing"
)

func TestReadFlash(t *testing.T) {
	for _, tc := range []struct{ start, size uint32 }{
		{flashBase, bootSize},
		{flashBase, 1},
		{mainBase + 7, 59},
		{mainBase + 7, 61},
		{0x080e0000, 0x20000}, // settings, up to the last byte of the flash
		{flashEnd - 1, 1},
		{flashEnd - 61, 61},
		{flashBase, flashEnd - flashBase},
	} {
		f := newFlash()

		b, err := readFlash(t.Context(), f, tc.start, tc.size, io.Discard)
		if err != nil || !bytes.Equal(b, f.mem[tc.start-flashBase:][:tc.size]) {
			t.Errorf("%08x+%x: %d bytes, %v", tc.start, tc.size, len(b), err)
		}

		for _, p := range f.sets {
			if len(p) != 9 || p[0] != 1 || !bytes.Equal(p[5:], make([]byte, 4)) {
				t.Errorf("%08x+%x: sent %x", tc.start, tc.size, p)
			}
		}
	}

	for _, tc := range []struct{ start, size uint32 }{
		{flashBase - 1, 2}, {flashBase, 0}, {flashEnd - 1, 2}, {flashEnd, 1}, {0x20000000, 16}, {flashBase, 0xffffffff},
	} {
		f := newFlash()
		if _, err := readFlash(t.Context(), f, tc.start, tc.size, io.Discard); err == nil || len(f.sets) != 0 {
			t.Errorf("accepted %08x+%x", tc.start, tc.size)
		}
	}

	// A loader built for another layout must stop the dump at the first chunk.
	f := newFlash()
	f.mem[mainBase-flashBase+3] = 0x08

	if _, err := readFlash(t.Context(), f, flashBase, bootSize, io.Discard); err == nil || f.reads != 1 {
		t.Errorf("wrong base: %d reads, %v", f.reads, err)
	}

	f = newFlash()
	f.stuck = true

	if _, err := readFlash(t.Context(), f, flashBase, bootSize, io.Discard); err == nil {
		t.Error("accepted a position that does not advance")
	}
}

func TestReadOnly(t *testing.T) {
	f := newFlash()
	l := readOnly{f}

	for id := byte(2); id <= 5; id++ {
		for _, n := range []int{5, 9, 13, loaderReportSize} {
			p := make([]byte, n)
			p[0] = id

			if err := l.SendFeatureReport(p); err == nil {
				t.Errorf("passed report %d of %d bytes", id, n)
			}
		}
	}

	if err := l.SendFeatureReport([]byte{1, 0, 0}); err == nil || len(f.sets) != 0 {
		t.Errorf("reached the loader: %x", f.sets)
	}
}
