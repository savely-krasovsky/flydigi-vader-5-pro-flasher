package si

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

// The loader is started only if every block reads back as sent and the ROM
// acknowledges the jump.
func TestLoaderStartGuards(t *testing.T) {
	blob, err := os.ReadFile(testkit.Stock(t, "br23loader.bin"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	const blocks = loaderSize / 512

	for _, tc := range []struct {
		name   string
		spoil  uint16 // the command whose reply is damaged
		nth    int    // which one of them
		calls  int    // commands sent before giving up
		jumped bool
		msg    string
	}{
		{"first block reads back wrong", 0xfd07, 1, 2, false, "the loader reads back differently"},
		{"last block reads back wrong", 0xfd07, blocks, 2 * blocks, false, "the loader reads back differently"},
		{"jump not acknowledged", 0xfb08, 1, 2*blocks + 1, true, "unexpected reply to the loader start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newFakeLoader(t, make([]byte, physicalFlashSize))
			l.Blob = blob
			seen := 0
			l.After = func(c testkit.SICommand, data []byte) error {
				if c.Op != tc.spoil {
					return nil
				}

				if seen++; seen == tc.nth {
					data[0] ^= 1
				}

				return nil
			}

			err := prepareLoader(context.Background(), blob, l.Exchange)
			if err == nil || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("got %v, want %q", err, tc.msg)
			}

			if l.Calls != tc.calls || l.Jumped != tc.jumped || l.Reads != 0 {
				t.Fatalf("calls=%d jumped=%t flash reads=%d", l.Calls, l.Jumped, l.Reads)
			}
		})
	}
}

// A dump is returned only if two complete reads agree.
func TestReadFlashNeedsTwoEqualPasses(t *testing.T) {
	flash := make([]byte, physicalFlashSize)
	for i := range flash {
		flash[i] = byte(i * 13)
	}

	const pages = physicalFlashSize / 256

	for _, at := range []uint32{0, 256, physicalFlashSize - 256} {
		l := newFakeLoader(t, flash)
		l.After = func(c testkit.SICommand, data []byte) error {
			if c.Op == 0xfd05 && l.Reads > pages && c.Addr == at {
				data[255] ^= 0x80
			}

			return nil
		}

		data, err := readFlash(context.Background(), l.Exchange)
		if err == nil || data != nil || !strings.Contains(err.Error(), "two full SI reads differ") {
			t.Fatalf("difference at %#x in the second pass accepted: %v", at, err)
		}

		if l.Reads != 2*pages {
			t.Fatalf("%d reads", l.Reads)
		}
	}
}

// After a reply that does not match what was just erased or programmed, the
// writer erases and programs nothing more.
func TestWriterStopsOnBadReadback(t *testing.T) {
	source, target := make([]byte, physicalFlashSize), make([]byte, firmware.SIFlashSize)
	for i := range source {
		source[i] = byte(i/256 + 1)
	}

	for i := range target {
		target[i] = byte(i/512 + 7)
	}

	for _, tc := range []struct {
		name  string
		spoil func(l *testkit.SILoader, c testkit.SICommand, last testkit.SICommand) bool
		msg   string
	}{
		{"erase not acknowledged", func(_ *testkit.SILoader, c, _ testkit.SICommand) bool {
			return c.Op == 0xfb01
		}, "unexpected sector erase response"},
		{"sector not blank after erase", func(_ *testkit.SILoader, c, last testkit.SICommand) bool {
			return c.Op == 0xfd05 && last.Op == 0xfb01 && c.Addr == last.Addr
		}, "the erased sector is not blank"},
		{"last page of the sector not blank", func(_ *testkit.SILoader, c, last testkit.SICommand) bool {
			return c.Op == 0xfd05 && last.Op == 0xfb01 && c.Addr == last.Addr+sectorSize-256
		}, "the erased sector is not blank"},
		{"neighbor changed by the first erase", func(l *testkit.SILoader, c, last testkit.SICommand) bool {
			return c.Op == 0xfd05 && last.Op == 0xfb01 && l.Writes == 1 && c.Addr == 2*sectorSize
		}, "a neighboring sector changed"},
		{"page reads back wrong", func(_ *testkit.SILoader, c, last testkit.SICommand) bool {
			return c.Op == 0xfd05 && last.Op == 0xfb04 && c.Addr == last.Addr
		}, "reads back differently"},
		{"later page reads back wrong", func(l *testkit.SILoader, c, last testkit.SICommand) bool {
			return c.Op == 0xfd05 && last.Op == 0xfb04 && c.Addr == last.Addr && l.Writes > 40
		}, "reads back differently"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newFakeLoader(t, bytes.Clone(source))
			l.Armed = true

			var last testkit.SICommand // the latest erase or program

			spoiled, writes := false, 0
			l.Before = func(c testkit.SICommand, _ []byte) (bool, error) {
				if spoiled && c.Op != 0xfd05 {
					t.Fatalf("command %#x at %#x sent after the bad reply", c.Op, c.Addr)
				}

				return false, nil
			}
			l.After = func(c testkit.SICommand, data []byte) error {
				if !spoiled && tc.spoil(l, c, last) {
					spoiled, writes = true, l.Writes
					data[0] ^= 1
				}

				if c.Op == 0xfb01 || c.Op == 0xfb04 {
					last = c
				}

				return nil
			}

			err := executePlan(context.Background(), l.Exchange, source, target)
			if err == nil || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("got %v, want %q", err, tc.msg)
			}

			if !spoiled || l.Writes != writes {
				t.Fatalf("bad reply sent: %t, erases and programs: %d then, %d at the end", spoiled, writes, l.Writes)
			}

			if !bytes.Equal(l.Flash[firmware.SIFlashSize:], source[firmware.SIFlashSize:]) {
				t.Fatal("protected tail changed")
			}
		})
	}
}
