package si

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func compatTestPayload(t *testing.T) ([]byte, []byte) {
	t.Helper()

	p := testkit.Stock(t, "si_chip_V3605.ufw")

	im, err := firmware.Read(p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	ref, err := firmware.SIPayload(im)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	full := bytes.Repeat([]byte{0xff}, physicalFlashSize)
	copy(full, ref)
	full[0x7d000] = 0x42
	full[0x7e000] = 0x11
	full[0x7f000] = 0x33

	return full, ref
}

func compatEncode(full, area []byte) {
	le.PutUint16(area[34:], firmware.UFWCRC(area[appOffset3605:appOffset3605+appLen3605]))
	le.PutUint16(area[32:], firmware.UFWCRC(area[34:64]))
	le.PutUint16(area[2:], firmware.UFWCRC(area[32:areaLen3605]))
	le.PutUint16(area, firmware.UFWCRC(area[2:32]))
	copy(full[areaBase3605:], firmware.UFWRegion(area, 0x5f0f, 0))
}

func TestFactoryAppArea3605(t *testing.T) {
	_, stock := compatTestPayload(t)
	if err := validateArea3605(area3605(stock)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCompatibleLighting(t *testing.T) {
	full, ref := compatTestPayload(t)
	if err := validateCompatibleLighting(full, ref); err != nil {
		t.Fatalf("stock rejected: %v", err)
	}

	variant := bytes.Clone(full)
	a := area3605(variant)
	n := 0

	for i := 0; i < appLen3605; i++ {
		if allowedPaletteByte(i) {
			a[appOffset3605+i] = byte(i % 239)
			n++
		}
	}

	if n != 198 {
		t.Fatalf("unexpected palette byte count %d", n)
	}

	compatEncode(variant, a)

	if verifiedSourceFlash(variant, 0x3605) {
		t.Fatal("modified payload accepted by exact stock guard")
	}

	if err := validateCompatibleLighting(variant, ref); err != nil {
		t.Fatalf("legal palette variant rejected: %v", err)
	}

	for _, tc := range []struct {
		name   string
		change func([]byte)
	}{
		{"bad boot", func(b []byte) { b[0] ^= 1 }},
		{"bad marker", func(b []byte) { b[firmware.SIFlashSize-1] ^= 1 }},
		{"outside declared code", func(b []byte) { b[firmware.SIFlashSize+17] = 0 }},
		{"bad crc", func(b []byte) { b[areaBase3605] ^= 1 }},
		{"corrupt palette", func(b []byte) { b[areaBase3605+appOffset3605+205659] ^= 1 }},
		{"arbitrary code with valid CRC", func(b []byte) { a := area3605(b); a[appOffset3605+10] ^= 1; compatEncode(b, a) }},
		{"startup black pixel with valid CRC", func(b []byte) { a := area3605(b); a[appOffset3605+0x320c1+20] ^= 1; compatEncode(b, a) }},
		{"cfg change with valid CRC", func(b []byte) {
			a := area3605(b)
			a[218140] ^= 1
			le.PutUint16(a[66:], firmware.UFWCRC(a[218140:219020]))
			le.PutUint16(a[64:], firmware.UFWCRC(a[66:96]))
			compatEncode(b, a)
		}},
		{"layout change with valid CRC", func(b []byte) {
			a := area3605(b)
			le.PutUint32(a[100:], 0x7b000)
			le.PutUint16(a[96:], firmware.UFWCRC(a[98:128]))
			compatEncode(b, a)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bytes.Clone(variant)
			tc.change(b)

			if validateCompatibleLighting(b, ref) == nil {
				t.Fatal("incompatible source accepted")
			}
		})
	}

	tail := bytes.Clone(variant)

	tail[0x7d001] ^= 1
	if err := validateCompatibleLighting(tail, ref); err != nil {
		t.Fatalf("live storage byte change should be preserved, not compared to a different device: %v", err)
	}
}

func TestCompatibleSourceOptIn(t *testing.T) {
	p := testkit.Stock(t, "si_chip_V3605.ufw")
	for _, tc := range []struct {
		path          string
		version       uint16
		enabled, want bool
	}{{p, 0x3605, true, true}, {"", 0x3605, true, false}, {p, 0x3518, true, false}, {p, 0x3605, false, true}, {"", 0x3605, false, true}} {
		b, err := CompatibleSourceReference(tc.path, tc.version, tc.enabled)
		if (err == nil) != tc.want {
			t.Fatal(tc, err)
		}

		if !tc.enabled && len(b) != 0 {
			t.Fatal("implicit compatible reference")
		}
	}
}

func TestCompatibleMockFactoryRollback(t *testing.T)    { runCompatibleMock(t, false) }
func TestCompatibleMockSameVersionRestore(t *testing.T) { runCompatibleMock(t, true) }
func runCompatibleMock(t *testing.T, same bool) {
	full, ref := compatTestPayload(t)

	lp, tp := testkit.Stock(t, "br23loader.bin"), testkit.Stock(t, "si_chip_V3518.ufw")
	if same {
		tp = testkit.Stock(t, "si_chip_V3605.ufw")
	}

	blob, err := os.ReadFile(lp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	target, err := firmware.Read(tp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want, err := firmware.SIPayload(target)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	a := area3605(full)

	for i := 0; i < appLen3605; i++ {
		if allowedPaletteByte(i) {
			a[appOffset3605+i] = byte(i % 239)
		}
	}

	compatEncode(full, a)

	if same && os.Getenv("VADER5_SI_COMPAT_LOCAL") != "" {
		var err error

		full, err = os.ReadFile(os.Getenv("VADER5_SI_COMPAT_LOCAL"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	type testCase struct {
		name                       string
		allow, fail, success, noop bool
	}

	cases := []testCase{
		{"implicit refused", false, false, false, false},
		{"compatible accepted", true, false, true, false},
		{"transport fails after mutation", true, true, false, false},
	}
	if same {
		cases = append(cases, testCase{"already stock no-op", true, false, false, true})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initial := bytes.Clone(full)
			if tc.noop {
				copy(initial, ref)
			}

			l := newFakeLoader(t, bytes.Clone(initial))
			l.Blob = blob
			l.After = func(c testkit.SICommand, _ []byte) error {
				if c.Op == 0xfb01 && tc.fail {
					return errors.New("synthetic uncertain erase response")
				}

				return nil
			}
			storage, confirmCount := l.Flash, 0

			var saved []byte

			access := fakeAccess(l, nil, nil)

			var reference []byte
			if tc.allow {
				reference = ref
			}

			sourceVersion := uint16(0x3605)
			if same && len(reference) == 0 {
				sourceVersion = 0x3518
			}

			err := flashJob{
				sourceVersion: sourceVersion, loader: blob, target: target, payload: want, reference: reference,
				save:    func(b []byte) error { saved = bytes.Clone(b); return nil },
				confirm: func(*firmware.Image) error { confirmCount++; return nil },
			}.run(context.Background(), "mock port", access, retryablePrewriteRead)
			if (err == nil) != tc.success || !bytes.Equal(saved, initial) || !bytes.Equal(storage[firmware.SIFlashSize:], initial[firmware.SIFlashSize:]) {
				t.Fatalf("err=%v writes=%d confirmed=%d", err, l.Writes, confirmCount)
			}

			var refusal *preWriteRefusal

			if tc.noop {
				if l.Writes != 0 || confirmCount != 0 || !errors.Is(err, errAlreadyFactory) || !bytes.Equal(storage, initial) {
					t.Fatal("no-op attempted modification", err)
				}

				a := device.Attachment{Kind: firmware.RF, Location: "mock"}
				id := device.Identity{Main: 0x7154, SI: 0x3605, Version: 0x1048}

				resets, waits := 0, 0

				reset := func(context.Context, string) error {
					resets++
					return errors.New("mock reset timeout")
				}
				wait := func(context.Context, device.Attachment, device.Identity) error {
					waits++
					return nil
				}

				err = recoverRefusal(context.Background(), a, id, err, reset, wait)
				if err != nil || resets != 1 || waits != 1 {
					t.Fatal("no-op return not verified", err, resets, waits)
				}
			} else if !tc.allow {
				if l.Writes != 0 || confirmCount != 0 || !errors.As(err, &refusal) {
					t.Fatal("implicit variant reached write or confirm", err)
				}
			} else if tc.fail {
				if l.Writes != 1 || confirmCount != 1 || errors.As(err, &refusal) {
					t.Fatal("post-write failure erroneously safe", err)
				}
			} else if l.Writes <= 1 || confirmCount != 1 || !bytes.Equal(storage[:firmware.SIFlashSize], want) {
				t.Fatal("factory target mismatch")
			}
		})
	}
}

// Optional local private fixture; no identifying data embedded in package.
func TestCompatibleLocalEvidence(t *testing.T) {
	p := os.Getenv("VADER5_SI_COMPAT_LOCAL")
	if p == "" {
		t.Skip("optional local source evidence")
	}

	_, ref := compatTestPayload(t)

	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if err = validateCompatibleLighting(b, ref); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
