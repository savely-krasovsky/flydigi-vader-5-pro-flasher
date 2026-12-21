package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
)

// fakeFlash follows the read handlers of Main 7.2.2.8: a host-controlled
// position added to the spare slot address, with no bounds. A read outside
// the flash would fault on the device and fails here.
type fakeFlash struct {
	mem    []byte
	offset uint32
	last   byte
	sets   [][]byte
	reads  int
	resets int
	stuck  bool // the position does not advance
}

func newFlash() *fakeFlash {
	f := &fakeFlash{mem: make([]byte, flashEnd-flashBase)}
	for i := range f.mem {
		f.mem[i] = byte(i ^ i>>8 ^ i>>16)
	}

	le.PutUint32(f.mem[mainBase-flashBase:], 0x2000a930)
	le.PutUint32(f.mem[mainBase-flashBase+4:], mainBase+0x101)

	return f
}

func (f *fakeFlash) SendFeatureReport(p []byte) error {
	f.sets = append(f.sets, bytes.Clone(p))
	f.last = p[0]

	if bytes.Equal(p, []byte{5, 0xa5, 0xa5, 0xa5, 0xa5}) {
		f.resets++
		return nil
	}

	if p[0] != 1 {
		return errors.New("write report reached the loader")
	}

	f.offset = le.Uint32(p[1:])

	return nil
}

func (f *fakeFlash) GetFeatureReport(p []byte) (int, error) {
	switch p[0] {
	case 1:
		le.PutUint32(p[1:], f.offset)
	case 2:
		addr := f.offset + spareBase
		if addr < flashBase || addr > flashEnd-loaderChunk {
			return 0, errors.New("fault")
		}

		f.reads++
		p[1], p[2] = loaderChunk, 0
		copy(p[3:], f.mem[addr-flashBase:])

		if !f.stuck {
			f.offset += loaderChunk
		}
	default:
		return 0, errors.New("unexpected report")
	}

	p[0] = f.last

	return len(p), nil
}

func (f *fakeFlash) Close() error { return nil }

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

func TestDump(t *testing.T) {
	for _, tc := range []struct{ name, failure string }{
		{"success", ""},
		{"receiver", "needs the controller"},
		{"exists", "exists"},
		{"rejected", "Main mode"},
		{"no loader", "Main loader"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				kind := rf
				if tc.name == "receiver" {
					kind = dongle
				}

				s, c, _ := probeSession(kind)
				if tc.name == "rejected" {
					c.replies = append(c.replies, reply(0x1f, 1))
				} else {
					c.replies = append(c.replies, reply(0x1f))
				}

				closed := false
				s.close = func() { closed = true }

				f := newFlash()
				w := &fakeDumpWaiter{l: f, ready: func() bool { return closed }}

				if tc.name == "no loader" {
					w.err = errors.New("absent")
				}

				path := filepath.Join(t.TempDir(), "boot.bin")
				if tc.name == "exists" {
					if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
						t.Fatal(err)
					}
				}

				var log bytes.Buffer

				u := updater{
					out:           &log,
					discover:      func() (attachment, error) { return s.attachment, nil },
					open:          func(attachment) (*session, error) { return s, nil },
					prepareLoader: func(attachment) (loaderWaiter, error) { return w, nil },
					ensureIdle:    func() error { return nil },
				}

				err := u.dump(t.Context(), options{cmd: "dump", path: path, start: flashBase, size: bootSize})
				if tc.failure != "" {
					if err == nil || !strings.Contains(err.Error(), tc.failure) {
						t.Fatalf("%v\n%s", err, &log)
					}

					got, _ := os.ReadFile(path)
					if want := map[bool]string{true: "keep"}[tc.name == "exists"]; string(got) != want {
						t.Errorf("left %q", got)
					}

					return
				}

				got, rerr := os.ReadFile(path)
				if err != nil || rerr != nil || !bytes.Equal(got, f.mem[:bootSize]) {
					t.Fatalf("%d bytes, %v, %v\n%s", len(got), err, rerr, &log)
				}

				if f.resets != 1 || strings.Contains(log.String(), "did not take") {
					t.Errorf("%d resets, log: %s", f.resets, &log)
				}

				if !strings.Contains(log.String(), "Nothing was written") || !strings.Contains(log.String(), "SHA-256") {
					t.Errorf("log: %s", &log)
				}
			})
		})
	}
}

func TestDumpLegacyWithoutAck(t *testing.T) {
	for _, tc := range []struct {
		name    string
		main    uint16
		version uint16
		mode    byte
		ok      bool
		mention string
	}{
		{"legacy firmware", 0x7154, 0x1026, 1, true, "did not acknowledge"},
		{"modern firmware", 0x7228, 0x1048, 0, false, "context deadline exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, c, _ := probeFixture(rf, tc.main, tc.version, tc.mode)
				closed := false
				s.close = func() { closed = true }

				f := newFlash()
				w := &fakeDumpWaiter{l: f, ready: func() bool { return closed }}

				path := filepath.Join(t.TempDir(), "boot.bin")

				var log bytes.Buffer

				u := updater{
					out:           &log,
					discover:      func() (attachment, error) { return s.attachment, nil },
					open:          func(attachment) (*session, error) { return s, nil },
					prepareLoader: func(attachment) (loaderWaiter, error) { return w, nil },
					ensureIdle:    func() error { return nil },
				}

				err := u.dump(t.Context(), options{cmd: "dump", path: path, start: flashBase, size: bootSize})
				if (tc.ok && err != nil) || (!tc.ok && (err == nil || !strings.Contains(err.Error(), tc.mention))) {
					t.Fatalf("%v\n%s", err, &log)
				}

				if tc.ok {
					got, rerr := os.ReadFile(path)
					if rerr != nil || !bytes.Equal(got, f.mem[:bootSize]) {
						t.Fatalf("%d bytes, %v", len(got), rerr)
					}

					if !closed || !w.closed || f.resets != 1 {
						t.Fatal("legacy dump did not complete through the loader")
					}
				} else if len(c.writes) != 3 || len(w.l.(*fakeFlash).sets) != 0 {
					t.Fatalf("modern no-ack dump reached loader: writes=%d", len(c.writes))
				}

				if tc.mention != "" && !strings.Contains(log.String()+fmt.Sprint(err), tc.mention) {
					t.Fatalf("missing %q in %q, %v", tc.mention, log.String(), err)
				}
			})
		})
	}
}

type fakeDumpWaiter struct {
	l      loader
	err    error
	ready  func() bool
	closed bool
}

func (w *fakeDumpWaiter) wait(context.Context) (loader, error) {
	if !w.ready() {
		return nil, errors.New("normal device still open")
	}

	return w.l, w.err
}

func (w *fakeDumpWaiter) Close() error {
	w.closed = true
	return nil
}
