package si

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestPostConfirmExactSourceRetry(t *testing.T) {
	expected := make([]byte, physicalFlashSize)
	for i := range expected {
		expected[i] = byte(i*7 + 11)
	}

	transient := errors.New("Win32 error31 simulated")

	for _, tc := range []struct {
		name                                                       string
		first, second, changed, partial, norChange, detach, cancel bool
		ok                                                         bool
		passes                                                     int
		msg                                                        string
	}{
		{name: "single complete pass", ok: true, passes: 1},
		{name: "one transient then full restart", first: true, ok: true, passes: 2},
		{name: "repeat transient", first: true, second: true, passes: 2, msg: "first error"},
		{name: "changed data", changed: true, passes: 1, msg: "the flash differs from the backup"},
		{name: "untouched byte", partial: true, passes: 1, msg: "the flash differs from the backup"},
		{name: "changed NOR after transient", first: true, norChange: true, passes: 1, msg: "another flash chip"},
		{name: "lost attachment", first: true, detach: true, passes: 1, msg: "attachment"},
		{name: "cancel", first: true, cancel: true, passes: 1, msg: "context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			identity := loaderIdentity{norID: 0xcd7013, bufferSize: 256}
			passes, pages := 0, 0
			firstFailed := false
			check := func() error {
				if tc.detach && firstFailed {
					return errors.New("attachment gone")
				}

				return nil
			}

			l := newFakeLoader(t, expected)
			l.ReadOnly = true
			l.Before = func(c testkit.SICommand, b []byte) (bool, error) {
				if c.Op != 0xfd05 {
					return false, nil
				}

				pos := c.Addr
				if pos == 0 {
					passes++
					pages = 0
				}

				pages++

				mask := byte(0xa5)
				if passes == 2 {
					mask = 0x5a
				}

				for i, v := range expected[pos : pos+256] {
					if b[i] != v^mask {
						t.Fatal("invalid per-byte contrasting prefill")
					}
				}

				if pos == 128*1024 && ((passes == 1 && tc.first) || (passes == 2 && tc.second)) {
					firstFailed = true

					if tc.norChange {
						l.ID = 0xcd7113
					}

					if tc.cancel {
						cancel()
					}

					return true, transient
				}

				if tc.partial && pos == 256 {
					copy(b[:255], expected[pos:pos+255])
					return true, nil
				}

				return false, nil
			}
			l.After = func(c testkit.SICommand, b []byte) error {
				if c.Op == 0xfd05 && tc.changed && c.Addr == 256 {
					b[0] ^= 1
				}

				return nil
			}

			err := confirmBackupStillExact(ctx, l.Exchange, check, &identity, expected, func(err error) bool { return errors.Is(err, transient) })
			if (err == nil) != tc.ok || passes != tc.passes || (!tc.ok && !strings.Contains(fmt.Sprint(err), tc.msg)) {
				t.Fatalf("err=%v passes=%d pages=%d", err, passes, pages)
			}

			if tc.ok && pages != physicalFlashSize/256 {
				t.Fatal("did not completely check source")
			}
		})
	}
}

func TestPostConfirmFullTransactionRetry(t *testing.T) {
	// The complete native mock uses stock references, never attached hardware.
	before, ref := compatTestPayload(t)
	targetPath := getFixture3518(t)
	loaderPath := getFixtureLoader(t)

	target, err := firmware.Read(targetPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want, err := firmware.SIPayload(target)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	blob := readFixtureBlob(t, loaderPath)
	transient := errors.New("mock Win31")

	for _, tc := range []struct {
		name                                    string
		retryFails, mismatch, changedID, cancel bool
		ok                                      bool
	}{
		{name: "recoverable postconfirm error", ok: true},
		{name: "second error", retryFails: true},
		{name: "source changed", mismatch: true},
		{name: "new NOR identity", changedID: true},
		{name: "cancelled", cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			l := newFakeLoader(t, bytes.Clone(before))
			l.Blob = blob
			approved, passes := false, 0

			// Only the reads between the confirmation and the first write are disturbed.
			l.Before = func(c testkit.SICommand, _ []byte) (bool, error) {
				if c.Op != 0xfd05 || !approved || l.Armed || l.Writes != 0 {
					return false, nil
				}

				if c.Addr == 0 {
					passes++
				}

				if c.Addr == 128*1024 && (passes == 1 || tc.retryFails) {
					if tc.changedID {
						l.ID = 0xcd7113
					}

					if tc.cancel {
						cancel()
					}

					return true, transient
				}

				return false, nil
			}
			l.After = func(c testkit.SICommand, b []byte) error {
				if c.Op == 0xfd05 && approved && !l.Armed && l.Writes == 0 && tc.mismatch && passes == 2 && c.Addr == 256 {
					b[0] ^= 1
				}

				return nil
			}

			storage, access := l.Flash, fakeAccess(l, nil, nil)

			err := flashJob{sourceVersion: 0x3605, loader: blob, target: target, payload: want, reference: ref, save: func(b []byte) error {
				if !bytes.Equal(b, before) {
					t.Fatal("backup differs")
				}

				return nil
			}, confirm: func(*firmware.Image) error { approved = true; return nil }}.run(ctx, "mock", access, func(err error) bool { return errors.Is(err, transient) })
			if (err == nil) != tc.ok {
				t.Fatalf("unexpected error: %v", err)
			}

			if tc.ok {
				if l.Writes == 0 || !bytes.Equal(storage[:firmware.SIFlashSize], want) || !bytes.Equal(storage[firmware.SIFlashSize:], before[firmware.SIFlashSize:]) {
					t.Fatal("target mismatch")
				}
			} else if l.Writes != 0 || !strings.Contains(err.Error(), "nothing was written to flash") {
				t.Fatal("unexpected mutation or diagnostic", l.Writes, err)
			}
		})
	}
}

func getFixture3518(t *testing.T) string {
	t.Helper()

	return testkit.Stock(t, "si_chip_V3518.ufw")
}

func getFixtureLoader(t *testing.T) string {
	t.Helper()

	return testkit.Stock(t, "br23loader.bin")
}

func readFixtureBlob(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	return b
}
