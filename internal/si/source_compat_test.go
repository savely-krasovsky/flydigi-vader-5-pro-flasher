package si

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func compatTestPayload(t *testing.T) ([]byte, []byte) {
	t.Helper()

	p := os.Getenv("VADER5_SI_3605")
	if p == "" {
		t.Skip("requires stock 3605 UFW")
	}

	im, err := firmware.Read(p)
	if err != nil {
		t.Fatal(err)
	}

	ref, err := firmware.SIPayload(im)
	if err != nil {
		t.Fatal(err)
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

// Rebuild the six SDFILE entries from the 3605 layout. The vendor supplies
// cfg_tool.bin. An optional app.bin comes from the si-reconstruction-v1 tag.
func TestFactoryAppArea3605(t *testing.T) {
	_, stock := compatTestPayload(t)

	original := area3605(stock)
	if err := validateArea3605(original); err != nil {
		t.Fatal(err)
	}

	const cfgOffset = appOffset3605 + appLen3605

	app := original[appOffset3605:cfgOffset]

	if path := os.Getenv("VADER5_SI_APP_3605"); path != "" {
		tagged, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(tagged, app) {
			t.Fatal("expected the exact 3605 application from si-reconstruction-v1")
		}

		t.Logf("verified %d bytes of app.bin against %s", len(tagged), path)
		app = tagged
	}

	area := bytes.Repeat([]byte{0xff}, areaLen3605)
	copy(area[appOffset3605:], app)
	copy(area[cfgOffset:], original[cfgOffset:areaLen3605])

	files := [...]struct {
		name           string
		offset, length uint32
		flags, align   byte
		last, dataCRC  uint16
	}{
		{"app_area_head", 0x1e000c0, areaLen3605, 0x83, 0xff, 1, 0},
		{"app.bin", appOffset3605, appLen3605, 0x82, 0xff, 0, 0},
		{"cfg_tool.bin", cfgOffset, areaLen3605 - cfgOffset, 0x82, 0xff, 0, firmware.UFWCRC(area[cfgOffset:])},
		{"VM", vmStart3605, 8192, 0x12, 0x81, 0, 0x0101},
		{"PRCT", 0, firmware.SIFlashSize, 0x92, 0x82, 0, 0xffff},
		{"BTIF", 0x7e000, 4096, 0x92, 0x81, 1, 0xffff},
	}

	for i, file := range files {
		entry := area[i*32 : (i+1)*32]
		le.PutUint16(entry[2:], file.dataCRC)
		le.PutUint32(entry[4:], file.offset)
		le.PutUint32(entry[8:], file.length)
		entry[12], entry[13] = file.flags, file.align
		le.PutUint16(entry[14:], file.last)
		copy(entry[16:], file.name+"\x00")

		// The partition records also keep the size or a placement rule
		// in the last four bytes of the name field.
		switch file.name {
		case "VM":
			le.PutUint32(entry[28:], file.length)
		case "PRCT":
			copy(entry[28:], "CODE")
		case "BTIF":
			copy(entry[28:], "AUTO")
		}

		le.PutUint16(entry, firmware.UFWCRC(entry[2:]))
	}

	// compatEncode finishes the app.bin and app_area_head CRCs. The rest
	// of the slot is erased until the updater's separate 16-byte marker.
	rebuilt := bytes.Repeat([]byte{0xff}, firmware.SIFlashSize-16)
	compatEncode(rebuilt, area)

	for i, b := range rebuilt[areaBase3605:] {
		if b != stock[areaBase3605+i] {
			t.Fatalf("SDFILE mismatch at flash offset %#x", areaBase3605+i)
		}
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
		{"bad boot", func(b []byte) { b[0] ^= 1 }}, {"bad marker", func(b []byte) { b[firmware.SIFlashSize-1] ^= 1 }}, {"outside declared code", func(b []byte) { b[firmware.SIFlashSize+17] = 0 }}, {"bad crc", func(b []byte) { b[areaBase3605] ^= 1 }}, {"corrupt palette", func(b []byte) { b[areaBase3605+appOffset3605+205659] ^= 1 }},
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
	p := os.Getenv("VADER5_SI_3605")
	if p == "" {
		t.Skip("requires stock 3605 UFW")
	}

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

	lp, tp := os.Getenv("VADER5_OPEN_LOADER"), os.Getenv("VADER5_SI_3518")
	if same {
		tp = os.Getenv("VADER5_SI_3605")
	}

	if lp == "" || tp == "" {
		t.Skip("requires stock 3518 UFW and public loader")
	}

	blob, err := os.ReadFile(lp)
	if err != nil {
		t.Fatal(err)
	}

	target, err := firmware.Read(tp)
	if err != nil {
		t.Fatal(err)
	}

	want, err := firmware.SIPayload(target)
	if err != nil {
		t.Fatal(err)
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
			t.Fatal(err)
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

			access := func(ctx context.Context, location string, action deviceAction) error {
				return action(func(ctx context.Context, out bool, c [16]byte, b []byte) error {
					if err := validateCommand(out, c, b, enabled); err != nil {
						t.Fatal(err)
					}

					op := binary.BigEndian.Uint16(c[:2])
					pos := binary.BigEndian.Uint32(c[2:6])

					switch op {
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
						writes++

						copy(storage[pos:pos+sectorSize], bytes.Repeat([]byte{0xff}, sectorSize))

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
				t.Fatalf("err=%v writes=%d confirmed=%d", err, writes, confirmCount)
			}

			var refusal *preWriteRefusal

			if tc.noop {
				if writes != 0 || confirmCount != 0 || !errors.Is(err, errAlreadyFactory) || !bytes.Equal(storage, initial) {
					t.Fatal("no-op attempted modification", err)
				}

				a := device.Attachment{Kind: firmware.RF, Location: "mock"}
				id := device.Identity{Main: 0x7154, SI: 0x3605, Version: 0x1048}

				resets, waits := 0, 0
				if err = recoverRefusal(context.Background(), a, id, err, func(context.Context, string) error { resets++; return errors.New("mock reset timeout") }, func(context.Context, device.Attachment, device.Identity) error { waits++; return nil }); err != nil || resets != 1 || waits != 1 {
					t.Fatal("no-op return not verified", err, resets, waits)
				}
			} else if !tc.allow {
				if writes != 0 || confirmCount != 0 || !errors.As(err, &refusal) {
					t.Fatal("implicit variant reached write or confirm", err)
				}
			} else if tc.fail {
				if writes != 1 || confirmCount != 1 || errors.As(err, &refusal) {
					t.Fatal("post-write failure erroneously safe", err)
				}
			} else if writes <= 1 || confirmCount != 1 || !bytes.Equal(storage[:firmware.SIFlashSize], want) {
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
		t.Fatal(err)
	}

	if err = validateCompatibleLighting(b, ref); err != nil {
		t.Fatal(err)
	}
}
