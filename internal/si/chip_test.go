package si

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestEntryFrame(t *testing.T) {
	legacy := entryFrame(device.Identity{Main: mainLegacy})
	if len(legacy) != 33 || !bytes.Equal(legacy[:7], []byte{0, 0x5a, 0xa5, 0x1f, 3, 2, 0x24}) ||
		!bytes.Equal(legacy[7:], make([]byte, 26)) {
		t.Fatalf("legacy frame %x", legacy)
	}

	current := entryFrame(device.Identity{Main: mainCurrent})
	if len(current) != 33 || !bytes.Equal(current[:6], []byte{0, 0x5a, 0xa5, 0x1f, 3, 2}) || current[6] != 0 || current[32] != 0x24 {
		t.Fatalf("current frame %x", current)
	}
}

func TestCheckController(t *testing.T) {
	wired := device.Attachment{Kind: firmware.RF, Location: "port"}

	for _, tc := range []struct {
		name string
		at   device.Attachment
		id   device.Identity
		ok   bool
	}{
		{"legacy Main", wired, device.Identity{Main: mainLegacy, SI: firmware.SI3518, Version: rfVersion}, true},
		{"current Main", wired, device.Identity{Main: mainCurrent, SI: firmware.SI3605, Version: rfVersion}, true},
		{"SI does not answer", wired, device.Identity{Main: mainCurrent, Version: rfVersion}, true},
		{"receiver", device.Attachment{Kind: firmware.Dongle, Location: "port"}, device.Identity{Main: mainCurrent, Version: rfVersion}, false},
		{"old radio", wired, device.Identity{Main: mainLegacy, Version: 0x1026}, false},
		{"another Main", wired, device.Identity{Main: 0x7300, Version: rfVersion}, false},
	} {
		if err := CheckController(tc.at, tc.id); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

// bench is a controller with its SI chip, as the operations see them.
type bench struct {
	t      *testing.T
	loader *testkit.SILoader
	log    []string
	// fail names the step that fails.
	fail string
	// inLoader tells that no controller answers and the chip is in BR23 mode.
	inLoader bool
	id       device.Identity
	// waited is the SI version the last wait asked for.
	waited uint16
}

func newBench(t *testing.T, flash []byte) *bench {
	t.Helper()

	b := &bench{
		t: t, loader: newFakeLoader(t, bytes.Clone(flash)),
		id: device.Identity{Main: mainCurrent, SI: firmware.SI3605, Version: rfVersion, UID: [13]byte{1}},
	}
	b.loader.Blob = loaderBlob
	// The ROM does not know the commands of the loader.
	b.loader.Before = func(c testkit.SICommand, _ []byte) (bool, error) {
		if (c.Op == opNORIdentity || c.Op == opBufferSize) && !b.loader.Jumped {
			return true, errors.New("the ROM rejects the command")
		}

		return false, nil
	}

	return b
}

func (b *bench) step(name string) error {
	b.log = append(b.log, name)
	if name == b.fail {
		return errors.New(name + " failed")
	}

	return nil
}

func (b *bench) ops() chipOps {
	at := device.Attachment{Kind: firmware.RF, Location: "port"}

	return chipOps{
		lock: func() (func(), error) { return func() {}, nil },
		link: device.Link{
			Idle: func() error { return nil },
			Discover: func() (device.Attachment, error) {
				if b.inLoader {
					return device.Attachment{}, device.ErrNotFound
				}

				return at, nil
			},
			Open:  func(device.Attachment) (*device.Session, error) { return &device.Session{Close: func() {}}, nil },
			Probe: func(context.Context, *device.Session) (device.Identity, error) { return b.id, b.step("probe") },
		},
		findLoader: func() (string, error) { return "port", b.step("find") },
		enter:      func(context.Context, *device.Session, device.Identity) error { return b.step("enter") },
		access: func(ctx context.Context, location string, action deviceAction) error {
			if location != "port" {
				b.t.Fatal("another port was opened")
			}

			if err := b.step("open"); err != nil {
				return err
			}

			return fakeAccess(b.loader, nil, nil)(ctx, location, action)
		},
		reset: func(_ context.Context, location string) error {
			if location != "port" || !b.loader.Jumped {
				b.t.Fatal("restart of another port or without the loader")
			}

			return b.step("reset")
		},
		wait: func(_ context.Context, _ *chip, si uint16) error {
			b.waited = si

			return b.step("wait")
		},
	}
}

func (b *bench) confirm(*firmware.Image) error { return b.step("confirm") }

func TestFlash(t *testing.T) {
	all := flashes(t)
	whole := []string{"probe", "confirm", "enter", "open", "reset", "wait"}

	for _, tc := range []struct {
		name          string
		flash, target string
		fail          string
		inLoader      bool
		running       bool
		saveFails     bool
		breakWrite    bool

		wantErr string // part of the error, empty for success
		want    []string
		written bool
		si      uint16
	}{
		{name: "factory upgrade", flash: "3518", target: "3605", want: whole, written: true, si: firmware.SI3605},
		{name: "factory rollback", flash: "3605", target: "3518", want: whole, written: true, si: firmware.SI3518},
		{name: "custom application", flash: "3605", target: "custom", want: whole, written: true},
		{name: "factory over custom", flash: "custom", target: "3605", want: whole, written: true, si: firmware.SI3605},
		{name: "already there", flash: "3605", target: "3605", want: whole, si: firmware.SI3605},
		{
			name: "chip found in the ROM", flash: "custom", target: "3605", inLoader: true,
			want: []string{"find", "confirm", "open", "reset", "wait"}, written: true, si: firmware.SI3605,
		},
		{
			name: "chip found with the loader running", flash: "3605", target: "custom", inLoader: true, running: true,
			want: []string{"find", "confirm", "open", "reset", "wait"}, written: true,
		},
		{name: "declined", flash: "3518", target: "3605", fail: "confirm", wantErr: "confirm failed", want: []string{"probe", "confirm"}},
		{
			name: "entry fails", flash: "3518", target: "3605", fail: "enter", wantErr: "did not enter loader mode",
			want: []string{"probe", "confirm", "enter"},
		},
		{
			name: "chip does not open", flash: "3518", target: "3605", fail: "open", wantErr: restartHint,
			want: []string{"probe", "confirm", "enter", "open"},
		},
		{name: "unknown flash", flash: "unknown", target: "3605", wantErr: "the controller is back", want: whole},
		{name: "custom over 3.5.1.8", flash: "3518", target: "custom", wantErr: "write the factory 3.6.0.5 image first", want: whole},
		{name: "backup not saved", flash: "3518", target: "3605", saveFails: true, wantErr: "disk full", want: whole},
		{
			name: "refused and not back", flash: "unknown", target: "3605", fail: "wait", wantErr: "wait failed", want: whole,
		},
		{
			name: "written and not back", flash: "3518", target: "3605", fail: "wait", wantErr: "wait failed", want: whole,
			written: true, si: firmware.SI3605,
		},
		{
			name: "restart request lost", flash: "3518", target: "3605", fail: "reset", want: whole,
			written: true, si: firmware.SI3605,
		},
		{
			name: "write breaks", flash: "3518", target: "3605", breakWrite: true, wantErr: "do not retry",
			want: []string{"probe", "confirm", "enter", "open"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initial := all[tc.flash]
			b := newBench(t, initial)
			b.fail, b.inLoader = tc.fail, tc.inLoader

			if tc.running {
				copy(b.loader.RAM, loaderBlob)
				b.loader.Jumped = true
			}

			if tc.breakWrite {
				programs := 0
				b.loader.After = func(c testkit.SICommand, _ []byte) error {
					if c.Op == opProgram {
						if programs++; programs == 40 {
							return errors.New("unplugged")
						}
					}

					return nil
				}
			}

			var tg *target

			switch tc.target {
			case "custom":
				tg = customTarget(t, testApp)
			default:
				tg = factoryTarget(t, "si_chip_V"+tc.target+".ufw")
			}

			var saved []byte

			err := flash(context.Background(), tg, func(data []byte) error {
				if tc.saveFails {
					return errors.New("disk full")
				}

				saved = bytes.Clone(data)

				return nil
			}, b.confirm, b.ops())

			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatal(err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("error %v, want %q", err, tc.wantErr)
			}

			if !slices.Equal(b.log, tc.want) {
				t.Fatalf("steps %v, want %v", b.log, tc.want)
			}

			if b.loader.Armed || !bytes.Equal(b.loader.Flash[firmware.SIFlashSize:], initial[firmware.SIFlashSize:]) {
				t.Fatal("the write guard stayed open or the settings area changed")
			}

			if slices.Contains(b.log, "open") && tc.fail != "open" && !tc.saveFails && !bytes.Equal(saved, initial) {
				t.Fatal("the backup is not the flash as it was")
			}

			if tc.breakWrite {
				if b.loader.Writes == 0 || strings.Contains(err.Error(), restartHint) {
					t.Fatal("a broken write was reported as harmless:", err)
				}

				return
			}

			if !tc.written {
				if b.loader.Writes != 0 || !bytes.Equal(b.loader.Flash, initial) {
					t.Fatal("the flash changed")
				}

				return
			}

			want, err := tg.payloadFor(initial)
			if err != nil || !bytes.Equal(b.loader.Flash[:firmware.SIFlashSize], want) {
				t.Fatal("the flash does not hold the target:", err)
			}

			if b.waited != tc.si {
				t.Fatalf("waited for SI %04x, want %04x", b.waited, tc.si)
			}

			if tc.running && !bytes.Equal(b.loader.RAM, loaderBlob) {
				t.Fatal("the running loader was overwritten")
			}
		})
	}
}

func TestBackupAndRestart(t *testing.T) {
	initial := flashes(t)["custom"]

	t.Run("backup", func(t *testing.T) {
		b := newBench(t, initial)

		var saved []byte

		err := backup(context.Background(), func(data []byte) error { saved = bytes.Clone(data); return nil }, b.ops())
		if err != nil || !bytes.Equal(saved, initial) || b.loader.Writes != 0 || b.waited != b.id.SI ||
			!slices.Equal(b.log, []string{"probe", "enter", "open", "reset", "wait"}) {
			t.Fatal(err, b.log)
		}
	})

	t.Run("backup of a chip in loader mode", func(t *testing.T) {
		b := newBench(t, initial)
		b.inLoader = true

		err := backup(context.Background(), func([]byte) error { return nil }, b.ops())
		if err != nil || b.waited != 0 || !slices.Equal(b.log, []string{"find", "open", "reset", "wait"}) {
			t.Fatal(err, b.log)
		}
	})

	t.Run("restart from the ROM", func(t *testing.T) {
		b := newBench(t, initial)

		if err := restart(context.Background(), b.ops()); err != nil || !b.loader.Jumped || b.loader.Reads != 0 ||
			!slices.Equal(b.log, []string{"find", "open", "reset", "wait"}) {
			t.Fatal(err, b.log)
		}
	})

	t.Run("restart without a chip", func(t *testing.T) {
		b := newBench(t, initial)
		b.fail = "find"

		if err := restart(context.Background(), b.ops()); err == nil || len(b.log) != 1 {
			t.Fatal(err, b.log)
		}
	})
}

func TestSameController(t *testing.T) {
	old := device.Identity{Main: mainCurrent, SI: firmware.SI3518, Version: rfVersion, UID: [13]byte{7}, CRC: 5}
	known := &chip{ctrl: &device.Device{ID: old}}

	updated := old
	updated.SI = firmware.SI3605

	other := updated
	other.UID[0]++

	radio := updated
	radio.CRC++

	for _, tc := range []struct {
		name string
		c    *chip
		id   device.Identity
		si   uint16
		ok   bool
	}{
		{"updated", known, updated, firmware.SI3605, true},
		{"any SI version", known, updated, 0, true},
		{"old SI version", known, old, firmware.SI3605, false},
		{"another board", known, other, firmware.SI3605, false},
		{"another radio image", known, radio, firmware.SI3605, false},
		{"chip found in loader mode", &chip{}, other, firmware.SI3605, true},
		{"chip found in loader mode, old SI", &chip{}, old, firmware.SI3605, false},
	} {
		if err := sameController(tc.c, tc.id, tc.si); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}

	if !errors.Is(sameController(known, other, 0), device.ErrOtherDevice) {
		t.Fatal("another board is not final")
	}
}

func TestOnlyLoaderPort(t *testing.T) {
	if p, err := onlyLoaderPort([]string{"a"}); err != nil || p != "a" {
		t.Fatal(p, err)
	}

	for _, ports := range [][]string{nil, {"a", "b"}} {
		if _, err := onlyLoaderPort(ports); err == nil {
			t.Fatal(ports, "gave a port")
		}
	}
}
