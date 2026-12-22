package main

import (
	"testing"
	"unsafe"
)

func TestSIWindowsPassThroughABI(t *testing.T) {
	var (
		p siSPTDirect
		b siSPTBuffer
	)

	if unsafe.Offsetof(p.transferLength) != 12 || unsafe.Offsetof(p.timeout) != 16 {
		t.Fatal("incorrect SCSI_PASS_THROUGH_DIRECT header")
	}

	if unsafe.Sizeof(uintptr(0)) == 8 {
		if unsafe.Sizeof(p) != 56 || unsafe.Offsetof(p.buffer) != 24 || unsafe.Offsetof(p.cdb) != 36 || unsafe.Offsetof(b.sense) != 56 {
			t.Fatal("incorrect 64-bit SPT ABI")
		}
	} else {
		if unsafe.Sizeof(p) != 44 || unsafe.Offsetof(p.buffer) != 20 || unsafe.Offsetof(p.cdb) != 28 || unsafe.Offsetof(b.sense) != 44 {
			t.Fatal("incorrect 32-bit SPT ABI")
		}
	}
}
