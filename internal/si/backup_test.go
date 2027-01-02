package si

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupAtomicExclusive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.bin")
	data := bytes.Repeat([]byte{0x12}, physicalFlashSize)

	d, err := prepareBackupDestination(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer d.close()

	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("destination exposed before commit")
	}

	if err = d.save(data); err != nil {
		t.Fatalf("unexpected error: %v", err)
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
		t.Fatalf("unexpected error: %v", err)
	}
	defer r.close()

	if err = os.WriteFile(race, []byte("existing"), 0o600); err != nil {
		t.Fatalf("unexpected error: %v", err)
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
		t.Fatalf("unexpected error: %v", err)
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
