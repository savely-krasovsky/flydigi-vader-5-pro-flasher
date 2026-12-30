package si

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func TestVerifiedPhysicalSourceDigest(t *testing.T) {
	for _, tc := range []struct {
		digest  string
		version uint16
		want    bool
	}{
		{physicalSHA256V3518, 0x3518, true},
		{physicalSHA256V3518AltMarker, 0x3518, true},
		{physicalSHA256V3605, 0x3605, true},
		{physicalSHA256V3518AltMarker, 0x3605, false},
		{physicalSHA256V3518AltMarker, 0x3517, false},
		{physicalSHA256V3518, 0x3605, false},
		{physicalSHA256V3605, 0x3518, false},
		{physicalSHA256V3518AltMarker[:63] + "0", 0x3518, false},
		{"", 0x0000, false},
	} {
		if verifiedSourceDigest(tc.digest, tc.version) != tc.want {
			t.Errorf("unexpected verdict for %04x/%s", tc.version, tc.digest)
		}
	}

	if physicalHash(0x3518) != physicalSHA256V3518 || physicalHash(0x3518) == physicalSHA256V3518AltMarker {
		t.Fatal("canonical optional UFW source digest changed")
	}
}

// Use the same synthetic settings for every mock upgrade. Real settings from
// an optional readback must never enter the mock storage.
func legacyMockFlash(source []byte) []byte {
	full := bytes.Repeat([]byte{0xff}, physicalFlashSize)
	copy(full, source[:firmware.SIFlashSize])

	for i := firmware.SIFlashSize; i < len(full); i += 83 {
		full[i] = byte(i % 251)
	}

	return full
}

func stock3518Payload(t *testing.T) []byte {
	t.Helper()

	img, err := firmware.Read(getFixture3518(t))
	if err != nil {
		t.Fatal(err)
	}

	stock, err := firmware.SIPayload(img)
	if err != nil {
		t.Fatal(err)
	}

	return stock
}

func alternate3518Fixture(t *testing.T) []byte {
	t.Helper()

	p := os.Getenv("VADER5_NATIVE_SI_3518_ALT")
	if p == "" {
		t.Skip("requires local evidence for the 3518 marker variant")
	}

	f, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}

	if len(f) != physicalFlashSize || !verifiedSourceFlash(f, 0x3518) {
		t.Fatal("local fixture is not recognized")
	}

	stock := stock3518Payload(t)

	if !bytes.Equal(f[:0x38fe0], stock[:0x38fe0]) ||
		!bytes.Equal(f[0x38ff8:0x38ffe], stock[0x38ff8:0x38ffe]) {
		t.Fatal("observed variant differs outside the known marker fields")
	}

	count := 0

	for i := 0x38fe0; i < firmware.SIFlashSize; i++ {
		if f[i] != stock[i] {
			count++
		}
	}

	if count != 17 {
		t.Fatal("unexpected marker difference count", count)
	}

	if err := validateOptionalSource(getFixture3518(t), 0x3518); err != nil {
		t.Fatal(err)
	}

	return legacyMockFlash(f)
}

func TestAlternate3518SourceGuard(t *testing.T) {
	f := alternate3518Fixture(t)
	if !verifiedSourceFlash(f, 0x3518) || verifiedSourceFlash(f, 0x3605) ||
		verifiedSourceFlash(f[:len(f)-1], 0x3518) {
		t.Fatal("wrong version or geometry")
	}

	for _, i := range []int{0, 0x1000, 0x38fdf} {
		f[i] ^= 1
		if verifiedSourceFlash(f, 0x3518) {
			t.Fatalf("changed code accepted: %x", i)
		}

		f[i] ^= 1
	}

	for i := 0x38fe0; i < firmware.SIFlashSize; i++ {
		f[i] ^= 1
		if verifiedSourceFlash(f, 0x3518) {
			t.Fatalf("arbitrary marker accepted: %x", i)
		}

		f[i] ^= 1
	}

	f[firmware.SIFlashSize] ^= 1
	if !verifiedSourceFlash(f, 0x3518) {
		t.Fatal("device settings should not enter source digest")
	}
}

func TestFactory3518MockUpgrade(t *testing.T) {
	runExactLegacyMockUpgrade(t, legacyMockFlash(stock3518Payload(t)), 0x3518)
}

func TestAlternate3518MockUpgrade(t *testing.T) {
	runExactLegacyMockUpgrade(t, alternate3518Fixture(t), 0x3518)
}

func runExactLegacyMockUpgrade(t *testing.T, before []byte, source uint16) {
	p := os.Getenv("VADER5_SI_3605")
	if p == "" {
		t.Skip("requires stock 3605 UFW")
	}

	target, err := firmware.Read(p)
	if err != nil {
		t.Fatal(err)
	}

	want, err := firmware.SIPayload(target)
	if err != nil {
		t.Fatal(err)
	}

	blob := readFixtureBlob(t, getFixtureLoader(t))

	for _, tc := range []struct {
		name                                   string
		alter                                  int
		cancel, changeAfterConfirm, damageTail bool
		wantSuccess                            bool
	}{
		{name: "exact source", alter: -1, wantSuccess: true},
		{name: "changed code refused", alter: 0x8000},
		{name: "changed marker refused", alter: 0x38ffe},
		{name: "cancel before write", alter: -1, cancel: true},
		{name: "changed tail after approval refused", alter: -1, changeAfterConfirm: true},
		{name: "postflight tail mismatch detected", alter: -1, damageTail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initial := bytes.Clone(before)
			if tc.alter >= 0 {
				initial[tc.alter] ^= 1
			}

			storage := bytes.Clone(initial)
			ram := make([]byte, len(blob))
			armed, writes, confirmCount := false, 0, 0

			var saved []byte

			access := func(_ context.Context, _ string, action deviceAction) error {
				return action(func(_ context.Context, out bool, c [16]byte, b []byte) error {
					if err := validateCommand(out, c, b, armed); err != nil {
						t.Fatal(err)
					}

					pos := binary.BigEndian.Uint32(c[2:6])
					switch op := binary.BigEndian.Uint16(c[:2]); op {
					case 0xfb06:
						copy(ram[pos-loaderAddress:], b)
					case 0xfd07:
						copy(b, ram[pos-loaderAddress:])
					case 0xfb08:
						b[0], b[1] = 0xfb, 0x08
					case 0xfc0a:
						b[0], b[1], b[2] = 0xfc, 0x0a, 3
						le.PutUint32(b[4:8], 0xcd7013)
					case 0xfc14:
						b[0], b[1] = 0xfc, 0x14
						binary.BigEndian.PutUint32(b[2:6], 256)
					case 0xfd05:
						copy(b, storage[pos:pos+uint32(len(b))])
					case 0xfb01:
						if pos+sectorSize > firmware.SIFlashSize {
							t.Fatal("erase outside validated code range")
						}

						writes++

						copy(storage[pos:pos+sectorSize], bytes.Repeat([]byte{0xff}, sectorSize))

						b[0], b[1] = 0xfb, 0x01
					case 0xfb04:
						if pos+uint32(len(b)) > firmware.SIFlashSize {
							t.Fatal("write outside validated code range")
						}

						writes++

						for i, v := range b {
							if storage[int(pos)+i]&v != v {
								t.Fatal("illegal NOR program")
							}

							storage[int(pos)+i] &= v
						}
					default:
						t.Fatal("unexpected command", op)
					}

					return nil
				}, func(v bool) {
					if !v && armed && tc.damageTail {
						storage[firmware.SIFlashSize] ^= 1
					}

					armed = v
				}, func() error { return nil })
			}

			job := flashJob{sourceVersion: source, loader: blob, target: target, payload: want,
				save: func(b []byte) error { saved = bytes.Clone(b); return nil },
				confirm: func(*firmware.Image) error {
					confirmCount++

					if tc.cancel {
						return errors.New("test refusal")
					}

					if tc.changeAfterConfirm {
						storage[firmware.SIFlashSize] ^= 1
					}

					return nil
				},
			}

			err := job.run(context.Background(), "mock", access, retryablePrewriteRead)
			if (err == nil) != tc.wantSuccess || !bytes.Equal(saved, initial) || armed {
				t.Fatalf("err=%v backup=%t armed=%t", err, bytes.Equal(saved, initial), armed)
			}

			if tc.wantSuccess {
				if confirmCount != 1 || writes == 0 || !bytes.Equal(storage[:firmware.SIFlashSize], want) ||
					!bytes.Equal(storage[firmware.SIFlashSize:], initial[firmware.SIFlashSize:]) {
					t.Fatal("wrong target or protected tail")
				}
			} else if tc.damageTail {
				var refusal *preWriteRefusal
				if writes == 0 || errors.As(err, &refusal) {
					t.Fatal("postflight failure misclassified", err)
				}
			} else {
				if writes != 0 || (tc.alter >= 0 && confirmCount != 0) {
					t.Fatal("refusal reached confirmation or writes", confirmCount, writes)
				}
			}
		})
	}
}
