package si

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// The only non-factory source layout verified on actual F5 silicon is the
// exact stock 3605 code with data-only waiting/startup color changes. Do not
// equate a valid app CRC with code ABI or persistent-storage compatibility.
// This policy requires the user to explicitly select the verified original
// 3605 UFW reference; arbitrary third-party executable changes remain refused.
const (
	areaBase3605  = 0x3000
	areaLen3605   = 219020
	appOffset3605 = 192
	appLen3605    = 217948
	vmStart3605   = 0x7c000
)

// CompatibleSourceReference checks the optional image of the installed version
// and returns its payload if a lighting-only variant is allowed.
func CompatibleSourceReference(path string, versionSource uint16, allowed bool) ([]byte, error) {
	if err := validateOptionalSource(path, versionSource); err != nil {
		return nil, err
	}

	if !allowed {
		return nil, nil
	}

	if versionSource != firmware.SI3605 || path == "" {
		return nil, errors.New("compatible lighting source requires exact stock SI 3.6.0.5 reference --source and stock 3.5.1.8 or stock 3.6.0.5 target")
	}

	img, err := firmware.Read(path)
	if err != nil {
		return nil, err
	}

	ref, err := firmware.SIPayload(img)
	if err != nil {
		return nil, err
	}

	if !verifiedSourceFlash(append(bytes.Clone(ref), make([]byte, physicalFlashSize-firmware.SIFlashSize)...), firmware.SI3605) {
		return nil, errors.New("stock source reference payload mismatch")
	}

	return ref, nil
}

func area3605(physical []byte) []byte {
	return firmware.UFWRegion(physical[areaBase3605:firmware.SIFlashSize-16], 0x5f0f, 0)
}

func validateArea3605(a []byte) error {
	if len(a) < areaLen3605 {
		return errors.New("short SI app area")
	}

	for _, off := range []int{0, 32, 64, 96, 128, 160} {
		h := a[off : off+32]
		if le.Uint16(h) != firmware.UFWCRC(h[2:]) {
			return errors.New("SI app directory header CRC mismatch")
		}
	}

	if le.Uint32(a[8:]) != areaLen3605 ||
		le.Uint32(a[36:]) != appOffset3605 ||
		le.Uint32(a[40:]) != appLen3605 ||
		le.Uint32(a[68:]) != 218140 ||
		le.Uint32(a[72:]) != 880 ||
		le.Uint32(a[100:]) != vmStart3605 ||
		le.Uint32(a[104:]) != 8192 ||
		le.Uint32(a[132:]) != 0 ||
		le.Uint32(a[136:]) != firmware.SIFlashSize ||
		le.Uint32(a[164:]) != 0x7e000 ||
		le.Uint32(a[168:]) != 4096 {
		return errors.New("SI directory / VM / protected / BTIF layout mismatch")
	}

	if firmware.UFWCRC(a[32:areaLen3605]) != le.Uint16(a[2:]) ||
		firmware.UFWCRC(a[appOffset3605:appOffset3605+appLen3605]) != le.Uint16(a[34:]) ||
		firmware.UFWCRC(a[218140:219020]) != le.Uint16(a[66:]) {
		return errors.New("SI app, area or cfg_tool CRC mismatch")
	}

	return nil
}

// Only the documented RGB triplets: six waiting colors and the existing lit
// pixels in startup bank 1. Timing, modes, black/unlit pixels, code, config,
// directory layout, bootloader, padding and physical marker remain identical.
// There is deliberately no claim that any arbitrary future app is compatible.
func allowedPaletteByte(appOffset int) bool {
	if appOffset >= 205659 && appOffset < 205677 {
		return true
	}

	for k, count := range []int{2, 4, 6, 8, 10, 10, 10, 10} {
		start := 0x320c1 + 20 + 30*k + 3*((10-count)/2)
		if appOffset >= start && appOffset < start+3*count {
			return true
		}
	}

	return false
}

func validateCompatibleLighting(before, reference []byte) error {
	if len(before) != physicalFlashSize ||
		len(reference) != firmware.SIFlashSize ||
		fmt.Sprintf("%x", sha256.Sum256(reference)) != physicalSHA256V3605 {
		return errors.New("SI compatible source requires exact 512 KiB read and pinned stock reference")
	}

	if !bytes.Equal(before[:areaBase3605], reference[:areaBase3605]) ||
		!bytes.Equal(before[firmware.SIFlashSize-16:firmware.SIFlashSize], reference[firmware.SIFlashSize-16:]) {
		return errors.New("SI boot or physical factory marker differs")
	}
	// The stock directory declares VM at 0x7c000, BTIF at 0x7e000, and
	// protected code prefix 0x39000. Unknown content in the gap is refused.
	// Live VM/BTIF/key storage at the high tail is NOT parsed or regenerated;
	// it is saved and preserved byte-for-byte just as for exact stock sources.
	for _, b := range before[firmware.SIFlashSize:vmStart3605] {
		if b != 0xff {
			return errors.New("unexpected data outside declared code/VM range")
		}
	}

	a, r := area3605(before), area3605(reference)
	if err := validateArea3605(a); err != nil {
		return err
	}

	if err := validateArea3605(r); err != nil {
		return err
	}

	for i, v := range a {
		if v == r[i] {
			continue
		}

		if i < 4 || (i >= 32 && i < 36) {
			continue
		}

		if allowedPaletteByte(i - appOffset3605) {
			continue
		}

		return fmt.Errorf("SI source contains non-palette change at physical offset %#x", areaBase3605+i)
	}

	return nil
}
