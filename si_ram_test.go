package main

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func TestRAMProbe(t *testing.T) {
	original := bytes.Repeat([]byte{0x42}, siRAMProbeSize)
	for failure := 0; failure <= 6; failure++ {
		mem := bytes.Clone(original)
		n := 0

		err := verifySIRAM(context.Background(), func(_ context.Context, out bool, cmd [16]byte, buf []byte) error {
			n++

			if cmd[2] != 0 || cmd[3] != 1 || cmd[4] != 0x20 || cmd[5] != 0 || len(buf) != siRAMProbeSize {
				t.Fatal("out of range RAM command")
			}

			if failure == n {
				return errors.New("injected transport failure")
			}

			if out {
				if cmd[0] != 0xfb || cmd[1] != 6 || le.Uint16(cmd[9:11]) != firmware.UFWCRC(buf) {
					t.Fatal("bad write command")
				}

				copy(mem, buf)
			} else {
				if cmd[0] != 0xfd || cmd[1] != 7 {
					t.Fatal("bad read command")
				}

				copy(buf, mem)
			}

			return nil
		})
		if failure == 0 {
			if err != nil || n != 6 || !bytes.Equal(mem, original) {
				t.Fatalf("RAM probe did not restore original: %d %v", n, err)
			}
		} else if err == nil || n != failure {
			t.Fatalf("continued after uncertain transfer %d: %d %v", failure, n, err)
		}
	}
}
