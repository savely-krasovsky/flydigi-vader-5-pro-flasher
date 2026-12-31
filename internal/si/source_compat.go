package si

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// The one modified firmware accepted as a source is stock 3.6.0.5 with other
// waiting and startup colors. It is compared with the factory image the user
// passes, and only the color bytes may differ.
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
		return nil, errors.New("a lighting-only source needs the factory SI 3.6.0.5 image as --source and factory 3.5.1.8 or 3.6.0.5 as the target")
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

// allowedPaletteByte tells whether a byte of the application belongs to a
// color that may differ: the six waiting colors and the lit pixels of startup
// bank 1.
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
		return errors.New("the boot code or the marker differs from factory SI 3.6.0.5")
	}
	// Between the firmware and the settings area at 0x7c000 the flash must
	// be blank. The settings themselves are not looked at: they are kept as
	// they are.
	for _, b := range before[firmware.SIFlashSize:vmStart3605] {
		if b != 0xff {
			return errors.New("unexpected data between the firmware and the settings area")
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

		return fmt.Errorf(
			"the installed SI differs from the factory one outside the colors, at flash offset %#x",
			areaBase3605+i,
		)
	}

	return nil
}
