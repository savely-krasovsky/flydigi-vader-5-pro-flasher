package si

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func TestBackupEntryFrame(t *testing.T) {
	old := device.Identity{Main: 0x7154, SI: 0x3605, Version: 0x1048}

	frame, err := backupEntryFrame(old)
	if err != nil || !bytes.Equal(frame, switchFrame()) {
		t.Fatal("legacy frame changed", err, frame)
	}

	old.SI = 0x3517
	if frame, err := backupEntryFrame(old); err != nil || !bytes.Equal(frame, switchFrame()) {
		t.Fatal("3517 legacy frame not accepted", err)
	}

	modern := device.Identity{Main: 0x7228, SI: 0x3605, Version: 0x1048}
	frame, err = backupEntryFrame(modern)
	want := make([]byte, 33)
	copy(want, []byte{0, 0x5a, 0xa5, 0x1f, 3, 2})

	want[32] = 0x24
	if err != nil || !bytes.Equal(frame, want) {
		t.Fatalf("GPA6 frame got %x want %x error %v", frame, want, err)
	}

	for _, bad := range []device.Identity{{Main: 0x7228, SI: 0x3518, Version: 0x1048}, {Main: 0x7154, SI: 0x3516, Version: 0x1048}, {Main: 0x7228, SI: 0x3605, Version: 0x1024}, {Main: 0x7229, SI: 0x3605, Version: 0x1048}} {
		if _, err := backupEntryFrame(bad); err == nil {
			t.Fatal("unsupported identity accepted", bad)
		}
	}

	a := device.Attachment{Kind: firmware.RF, Location: "port"}

	id := device.Identity{Main: 0x7228, SI: 0x3605, Version: 0x1048, CRC: 123, UID: [13]byte{1, 2, 3}}
	if err := verifyBackupReturn(a, a, id, id); err != nil {
		t.Fatal(err)
	}

	for _, altered := range []device.Identity{{Main: 0x7154}, {SI: 0x3518}, {Version: 0x1047}, {CRC: 124}, {UID: [13]byte{4}}} {
		if verifyBackupReturn(a, a, id, altered) == nil {
			t.Fatal("changed normal identity accepted")
		}
	}

	b := a

	b.Location = "different"
	if verifyBackupReturn(a, b, id, id) == nil {
		t.Fatal("changed port accepted")
	}

	b = a

	b.Kind = firmware.Dongle
	if validateBackupIdentity(b, id) == nil {
		t.Fatal("receiver accepted")
	}
}

func TestBackupAtomicExclusive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.bin")
	data := bytes.Repeat([]byte{0x12}, physicalFlashSize)

	d, err := prepareBackupDestination(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()

	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("destination exposed before commit")
	}

	if err = d.save(data); err != nil {
		t.Fatal(err)
	}

	back, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(back, data) {
		t.Fatal("published backup incorrect", err)
	}

	if _, err = prepareBackupDestination(path); err == nil {
		t.Fatal("existing output accepted")
	}

	race := filepath.Join(dir, "race.bin")

	r, err := prepareBackupDestination(race)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()

	if err = os.WriteFile(race, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err = r.save(data); err == nil {
		t.Fatal("racing existing output overwritten")
	}

	back, err = os.ReadFile(race)
	if err != nil || string(back) != "existing" {
		t.Fatal("racing output not preserved", err)
	}

	wrong := filepath.Join(dir, "wrong.bin")

	x, err := prepareBackupDestination(wrong)
	if err != nil {
		t.Fatal(err)
	}

	x.close()

	if _, err = os.Stat(wrong); !os.IsNotExist(err) {
		t.Fatal("cleanup publishes output")
	}
}

func TestBackupCanaryReads(t *testing.T) {
	for _, bad := range []string{"", "untouched", "partial", "changed", "error"} {
		n := 0

		data, err := readFlashCanary(t.Context(), func(_ context.Context, out bool, c [16]byte, b []byte) error {
			n++

			if out || binary.BigEndian.Uint16(c[:2]) != 0xfd05 || len(b) != 256 {
				t.Fatal("non-read operation")
			}

			first := n <= physicalFlashSize/256

			want := byte(0xa5)
			if !first {
				want = 0x5a
			}

			if !bytes.Equal(b, bytes.Repeat([]byte{want}, 256)) {
				t.Fatal("prefill lost")
			}

			if bad == "error" && n == 2 {
				return errors.New("read failure")
			}

			if bad == "untouched" {
				return nil
			}

			for i := range b {
				if bad == "partial" && i == 255 {
					continue
				}

				b[i] = byte(i) ^ byte(binary.BigEndian.Uint32(c[2:6])>>8)
			}

			if bad == "changed" && !first {
				b[0] ^= 1
			}

			return nil
		})
		if bad == "" {
			if err != nil || len(data) != physicalFlashSize || n != 2*physicalFlashSize/256 {
				t.Fatal("good reads rejected", err, n)
			}
		} else if err == nil {
			t.Fatal("bad reads accepted", bad)
		}
	}
}

func TestBackupTransaction(t *testing.T) {
	for _, tc := range []struct {
		name           string
		fail           string
		currentAllowed bool
		resetErr       bool
		want           []string
	}{
		{"modern ok", "", true, false, []string{"idle", "lock", "discover", "open", "probe", "discover", "enter", "read", "save", "reset", "wait", "unlock"}},
		{"modern opt-in required", "", false, false, []string{"idle", "lock", "discover", "open", "probe", "unlock"}},
		{"entry fails", "enter", true, false, []string{"idle", "lock", "discover", "open", "probe", "discover", "enter", "unlock"}},
		{"read fails", "read", true, false, []string{"idle", "lock", "discover", "open", "probe", "discover", "enter", "read", "unlock"}},
		{"save fails", "save", true, false, []string{"idle", "lock", "discover", "open", "probe", "discover", "enter", "read", "save", "unlock"}},
		{"cancel after save", "cancel", true, false, []string{"idle", "lock", "discover", "open", "probe", "discover", "enter", "read", "save", "unlock"}},
		{"return fails", "wait", true, false, []string{"idle", "lock", "discover", "open", "probe", "discover", "enter", "read", "save", "reset", "wait", "unlock"}},
		{"reset response interrupted then verified return", "", true, true, []string{"idle", "lock", "discover", "open", "probe", "discover", "enter", "read", "save", "reset", "wait", "unlock"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			log := []string{}
			step := func(s string) error {
				log = append(log, s)
				if tc.fail == s {
					return errors.New(s + " failure")
				}

				return nil
			}
			a := device.Attachment{Kind: firmware.RF, Location: "verified"}
			id := device.Identity{Main: 0x7228, SI: 0x3605, Version: 0x1048}
			data := bytes.Repeat([]byte{0x43}, physicalFlashSize)
			ops := backupOps{idle: func() error { return step("idle") }, lock: func() (func(), error) { return func() { _ = step("unlock") }, step("lock") }, discover: func() (device.Attachment, error) { return a, step("discover") }, open: func(device.Attachment) (*device.Session, error) {
				return &device.Session{Close: func() {}}, step("open")
			}, probe: func(context.Context, *device.Session) (device.Identity, error) { return id, step("probe") }, enter: func(_ context.Context, _ *device.Session, i device.Identity) error {
				if i != id {
					t.Fatal("wrong identity")
				}

				return step("enter")
			}, read: func(_ context.Context, l string, _ []byte) ([]byte, error) {
				if l != a.Location {
					t.Fatal("wrong port")
				}

				return data, step("read")
			}, save: func(got []byte) error {
				if !bytes.Equal(got, data) {
					t.Fatal("partial data")
				}

				if tc.fail == "cancel" {
					cancel()
				}

				return step("save")
			}, reset: func(_ context.Context, l string) error {
				if l != a.Location {
					t.Fatal("wrong port")
				}

				_ = step("reset")

				if tc.resetErr {
					return errors.New("USB disappeared")
				}

				return nil
			}, wait: func(_ context.Context, b device.Attachment, i device.Identity) error {
				if b != a || i != id {
					t.Fatal("wrong normal identity")
				}

				return step("wait")
			}}
			err := runBackup(ctx, nil, tc.currentAllowed, ops)

			wantOK := tc.currentAllowed && tc.fail == ""
			if (err == nil) != wantOK || !slices.Equal(log, tc.want) {
				t.Fatalf("got %v %v want %v", log, err, tc.want)
			}

			if tc.fail == "save" && !strings.Contains(err.Error(), "nothing was written to flash") {
				t.Fatal(err)
			}
		})
	}
}
