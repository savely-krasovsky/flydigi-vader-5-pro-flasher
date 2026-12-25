package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"
)

func compatTestPayload(t *testing.T) ([]byte, []byte) {
	t.Helper()

	p := os.Getenv("VADER5_SI_3605")
	if p == "" {
		t.Skip("requires stock 3605 UFW")
	}

	im, e := readImage(p)
	if e != nil {
		t.Fatal(e)
	}

	ref, e := siFactoryPayload(im)
	if e != nil {
		t.Fatal(e)
	}

	full := bytes.Repeat([]byte{0xff}, siPhysicalFlashSize)
	copy(full, ref)
	full[0x7d000] = 0x42
	full[0x7e000] = 0x11
	full[0x7f000] = 0x33

	return full, ref
}
func compatEncode(full, area []byte) {
	le.PutUint16(area[34:], ufwCRC(area[si3605AppOffset:si3605AppOffset+si3605AppLen]))
	le.PutUint16(area[32:], ufwCRC(area[34:64]))
	le.PutUint16(area[2:], ufwCRC(area[32:si3605AreaLen]))
	le.PutUint16(area, ufwCRC(area[2:32]))
	copy(full[si3605AreaBase:], ufwRegion(area, 0x5f0f, 0))
}
func TestSICompatibleLighting(t *testing.T) {
	full, ref := compatTestPayload(t)
	if e := validateSI3605CompatibleLighting(full, ref); e != nil {
		t.Fatalf("stock rejected: %v", e)
	}

	variant := bytes.Clone(full)
	a := si3605Area(variant)
	n := 0

	for i := 0; i < si3605AppLen; i++ {
		if si3605AllowedPaletteByte(i) {
			a[si3605AppOffset+i] = byte(i % 239)
			n++
		}
	}

	if n != 198 {
		t.Fatalf("unexpected palette byte count %d", n)
	}

	compatEncode(variant, a)

	if verifiedSISourceFlash(variant, 0x3605) {
		t.Fatal("modified payload accepted by exact stock guard")
	}

	if e := validateSI3605CompatibleLighting(variant, ref); e != nil {
		t.Fatalf("legal palette variant rejected: %v", e)
	}

	for _, tc := range []struct {
		name   string
		change func([]byte)
	}{
		{"bad boot", func(b []byte) { b[0] ^= 1 }}, {"bad marker", func(b []byte) { b[siFlashSize-1] ^= 1 }}, {"outside declared code", func(b []byte) { b[siFlashSize+17] = 0 }}, {"bad crc", func(b []byte) { b[si3605AreaBase] ^= 1 }}, {"corrupt palette", func(b []byte) { b[si3605AreaBase+si3605AppOffset+205659] ^= 1 }},
		{"arbitrary code with valid CRC", func(b []byte) { a := si3605Area(b); a[si3605AppOffset+10] ^= 1; compatEncode(b, a) }},
		{"startup black pixel with valid CRC", func(b []byte) { a := si3605Area(b); a[si3605AppOffset+0x320c1+20] ^= 1; compatEncode(b, a) }},
		{"cfg change with valid CRC", func(b []byte) {
			a := si3605Area(b)
			a[218140] ^= 1
			le.PutUint16(a[66:], ufwCRC(a[218140:219020]))
			le.PutUint16(a[64:], ufwCRC(a[66:96]))
			compatEncode(b, a)
		}},
		{"layout change with valid CRC", func(b []byte) {
			a := si3605Area(b)
			le.PutUint32(a[100:], 0x7b000)
			le.PutUint16(a[96:], ufwCRC(a[98:128]))
			compatEncode(b, a)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bytes.Clone(variant)
			tc.change(b)

			if validateSI3605CompatibleLighting(b, ref) == nil {
				t.Fatal("incompatible source accepted")
			}
		})
	}

	tail := bytes.Clone(variant)

	tail[0x7d001] ^= 1
	if e := validateSI3605CompatibleLighting(tail, ref); e != nil {
		t.Fatalf("live storage byte change should be preserved, not compared to a different device: %v", e)
	}
}
func TestSICompatibleSourceOptIn(t *testing.T) {
	p := os.Getenv("VADER5_SI_3605")
	if p == "" {
		t.Skip("requires stock 3605 UFW")
	}

	for _, tc := range []struct {
		path          string
		version       uint16
		enabled, want bool
	}{{p, 0x3605, true, true}, {"", 0x3605, true, false}, {p, 0x3518, true, false}, {p, 0x3605, false, true}, {"", 0x3605, false, true}} {
		b, e := siCompatibleSourceReference(tc.path, tc.version, tc.enabled)
		if (e == nil) != tc.want {
			t.Fatal(tc, e)
		}

		if !tc.enabled && len(b) != 0 {
			t.Fatal("implicit compatible reference")
		}
	}

	c := newCommand(func(_ context.Context, o options) error {
		if !o.compatibleLightingSource {
			t.Fatal("missing explicit opt-in")
		}

		return nil
	})
	if e := c.Run(context.Background(), []string{"flasher", "flash", "--compatible-lighting-source", "--source", p, "si", p}); e != nil {
		t.Fatal(e)
	}

	c = newCommand(func(_ context.Context, o options) error { t.Fatal("SI flag accepted for Main"); return nil })
	if e := c.Run(context.Background(), []string{"flasher", "flash", "--compatible-lighting-source", "main", p}); e == nil || !strings.Contains(e.Error(), "SI flags") {
		t.Fatal(e)
	}
}

func TestSICompatibleMockFactoryRollback(t *testing.T)    { runSICompatibleMock(t, false) }
func TestSICompatibleMockSameVersionRestore(t *testing.T) { runSICompatibleMock(t, true) }
func runSICompatibleMock(t *testing.T, same bool) {
	full, ref := compatTestPayload(t)

	lp, tp := os.Getenv("VADER5_OPEN_LOADER"), os.Getenv("VADER5_SI_3518")
	if same {
		tp = os.Getenv("VADER5_SI_3605")
	}

	if lp == "" || tp == "" {
		t.Skip("requires stock 3518 UFW and public loader")
	}

	blob, e := os.ReadFile(lp)
	if e != nil {
		t.Fatal(e)
	}

	target, e := readImage(tp)
	if e != nil {
		t.Fatal(e)
	}

	want, e := siFactoryPayload(target)
	if e != nil {
		t.Fatal(e)
	}

	a := si3605Area(full)

	for i := 0; i < si3605AppLen; i++ {
		if si3605AllowedPaletteByte(i) {
			a[si3605AppOffset+i] = byte(i % 239)
		}
	}

	compatEncode(full, a)

	if same && os.Getenv("VADER5_SI_COMPAT_LOCAL") != "" {
		var e error

		full, e = os.ReadFile(os.Getenv("VADER5_SI_COMPAT_LOCAL"))
		if e != nil {
			t.Fatal(e)
		}
	}

	type testCase struct {
		name                       string
		allow, fail, success, noop bool
	}

	cases := []testCase{{"implicit refused", false, false, false, false}, {"compatible accepted", true, false, true, false}, {"transport fails after mutation", true, true, false, false}}
	if same {
		cases = append(cases, testCase{"already stock no-op", true, false, false, true})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initial := bytes.Clone(full)
			if tc.noop {
				copy(initial, ref)
			}

			storage := bytes.Clone(initial)
			ram := make([]byte, len(blob))
			writes, confirmCount := 0, 0
			enabled := false

			var saved []byte

			access := func(ctx context.Context, location string, action func(siExchange, func(bool), func() error) error) error {
				return action(func(ctx context.Context, out bool, c [16]byte, b []byte) error {
					if e := validateSIOpenCommand(out, c, b, enabled); e != nil {
						t.Fatal(e)
					}

					op := binary.BigEndian.Uint16(c[:2])
					pos := binary.BigEndian.Uint32(c[2:6])

					switch op {
					case 0xfb06:
						copy(ram[pos-siROMAddress:], b)
					case 0xfd07:
						copy(b, ram[pos-siROMAddress:])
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
						writes++

						copy(storage[pos:pos+siSectorSize], bytes.Repeat([]byte{0xff}, siSectorSize))

						b[0], b[1] = 0xfb, 0x01

						if tc.fail {
							return errors.New("synthetic uncertain erase response")
						}
					case 0xfb04:
						writes++

						for i, v := range b {
							if storage[int(pos)+i]&v != v {
								t.Fatal("illegal NOR program")
							}

							storage[int(pos)+i] &= v
						}
					default:
						t.Fatal("unexpected op", op)
					}

					return nil
				}, func(v bool) { enabled = v }, func() error { return nil })
			}

			var reference []byte
			if tc.allow {
				reference = ref
			}

			e := flashSIOpenPrepared(context.Background(), "mock port", blob, target, want, reference, func(b []byte) error { saved = bytes.Clone(b); return nil }, func(*image) error { confirmCount++; return nil }, access)
			if (e == nil) != tc.success || !bytes.Equal(saved, initial) || !bytes.Equal(storage[siFlashSize:], initial[siFlashSize:]) {
				t.Fatalf("err=%v writes=%d confirmed=%d", e, writes, confirmCount)
			}

			var refusal *siPreWriteRefusal

			if tc.noop {
				if writes != 0 || confirmCount != 0 || !errors.Is(e, errSIAlreadyFactory) || !bytes.Equal(storage, initial) {
					t.Fatal("no-op attempted modification", e)
				}

				a := attachment{kind: rf, location: "mock"}
				id := identity{main: 0x7154, si: 0x3605, version: 0x1048}

				resets, waits := 0, 0
				if e = recoverSIRefusal(context.Background(), a, id, e, func(context.Context, string) error { resets++; return errors.New("mock reset timeout") }, func(context.Context, attachment, identity) error { waits++; return nil }); e != nil || resets != 1 || waits != 1 {
					t.Fatal("no-op return not verified", e, resets, waits)
				}
			} else if !tc.allow {
				if writes != 0 || confirmCount != 0 || !errors.As(e, &refusal) {
					t.Fatal("implicit variant reached write or confirm", e)
				}
			} else if tc.fail {
				if writes != 1 || confirmCount != 1 || errors.As(e, &refusal) {
					t.Fatal("post-write failure erroneously safe", e)
				}
			} else if writes <= 1 || confirmCount != 1 || !bytes.Equal(storage[:siFlashSize], want) {
				t.Fatal("factory target mismatch")
			}
		})
	}
}

// Optional local private fixture; no identifying data embedded in package.
func TestSICompatibleLocalEvidence(t *testing.T) {
	p := os.Getenv("VADER5_SI_COMPAT_LOCAL")
	if p == "" {
		t.Skip("optional local source evidence")
	}

	_, ref := compatTestPayload(t)

	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}

	if e = validateSI3605CompatibleLighting(b, ref); e != nil {
		t.Fatal(e)
	}
}
