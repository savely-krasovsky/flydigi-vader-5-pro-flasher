package si

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsPassThroughABI(t *testing.T) {
	var (
		p sptDirect
		b sptBuffer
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

func TestWindowsDirectReadPrefill(t *testing.T) {
	data := bytes.Repeat([]byte{0xa5}, 256)
	buf := make([]byte, len(data))
	c := loaderCDB(0xfd05, 0, 256, nil)
	prefillDirectBuffer(false, c[:], data, buf)

	if !bytes.Equal(data, buf) {
		t.Fatal("Windows aligned read buffer lost caller canary")
	}

	clear(buf)

	c = loaderCDB(0xfc0a, 0, 0, nil)
	prefillDirectBuffer(false, c[:], data, buf)

	if !bytes.Equal(buf, make([]byte, len(data))) {
		t.Fatal("non-flash-read buffer behavior changed")
	}
}

func TestWindowsReadinessErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		err error
		ok  bool
	}{
		{windows.ERROR_GEN_FAILURE, true},
		{windows.ERROR_NOT_READY, true},
		{windows.ERROR_DEVICE_NOT_CONNECTED, false},
		{windows.ERROR_ACCESS_DENIED, false},
		{windows.ERROR_SEM_TIMEOUT, false},
		{errors.New("wrong INQUIRY"), false},
	} {
		if transientStorageError(fmt.Errorf("DeviceIoControl: %w", tc.err)) != tc.ok {
			t.Fatal(tc)
		}
	}
}

func TestRepeatTransfer(t *testing.T) {
	transient := fmt.Errorf("DeviceIoControl: %w", windows.ERROR_GEN_FAILURE)
	final := errors.New("wrong data")
	ok := func() error { return nil }

	for _, tc := range []struct {
		name  string
		fails []error
		check error
		calls int
		want  error
	}{
		{"clean", nil, nil, 1, nil},
		{"one transient error", []error{transient}, nil, 2, nil},
		{"three transient errors", []error{transient, transient, transient}, nil, 4, nil},
		{"always failing", []error{transient, transient, transient, transient}, nil, 4, transient},
		{"another error", []error{final}, nil, 1, final},
		{"reconnected", []error{transient}, final, 1, final},
	} {
		calls := 0
		read := func() error {
			calls++
			if calls <= len(tc.fails) {
				return tc.fails[calls-1]
			}

			return nil
		}

		check := ok
		if tc.check != nil {
			check = func() error { return tc.check }
		}

		err := repeatTransfer(context.Background(), "read", 0x1000, time.Second, read, check)
		if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) || calls != tc.calls {
			t.Fatalf("%s: %d reads, %v", tc.name, calls, err)
		}
	}
}

func TestRepeatable(t *testing.T) {
	for _, tc := range []struct {
		out  bool
		op   uint16
		want string
	}{
		{false, opFlashRead, "read"},
		{false, opErase, "erase"},
		{true, opProgram, "program"},
		{true, opFlashRead, ""},
		{false, opProgram, ""},
		{true, opRAMWrite, ""},
		{false, opRAMRead, ""},
		{false, opJump, ""},
		{false, opRunApp, ""},
		{false, opNORIdentity, ""},
	} {
		if got := repeatable(tc.out, tc.op); got != tc.want {
			t.Fatalf("%v %#x: %q", tc.out, tc.op, got)
		}
	}
}
