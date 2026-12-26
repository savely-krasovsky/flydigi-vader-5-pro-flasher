package main

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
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

func TestSIWindowsDirectReadPrefill(t *testing.T) {
	data := bytes.Repeat([]byte{0xa5}, 256)
	buf := make([]byte, len(data))
	c := siOpenCDB(0xfd05, 0, 256, nil)
	prefillSIWindowsDirectBuffer(false, c[:], data, buf)

	if !bytes.Equal(data, buf) {
		t.Fatal("Windows aligned read buffer lost caller canary")
	}

	clear(buf)

	c = siOpenCDB(0xfc0a, 0, 0, nil)
	prefillSIWindowsDirectBuffer(false, c[:], data, buf)

	if !bytes.Equal(buf, make([]byte, len(data))) {
		t.Fatal("non-flash-read buffer behavior changed")
	}
}

func TestSIWindowsReadinessErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		err error
		ok  bool
	}{{windows.ERROR_GEN_FAILURE, true}, {windows.ERROR_NOT_READY, true}, {windows.ERROR_DEVICE_NOT_CONNECTED, false}, {windows.ERROR_ACCESS_DENIED, false}, {windows.ERROR_SEM_TIMEOUT, false}, {errors.New("wrong INQUIRY"), false}} {
		if siWindowsTransientStorage(fmt.Errorf("DeviceIoControl: %w", tc.err)) != tc.ok {
			t.Fatal(tc)
		}
	}
}
