package firmware

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
)

// A custom SI image is the factory 3.6.0.5 flash with another application.
// The directory keeps the factory offsets and lengths, so a shorter
// application is padded, and only the application bytes and the checksums
// over them differ. The rest is taken from the flash of the chip itself, which
// is why no factory file is needed to write one.
const (
	siCustomAppSize = 217948
	siCustomCfg     = siDirSize + siCustomAppSize
	siCustomArea    = siCustomCfg + siCfgSize
)

// siContainer3605 is the digest siContainerDigest gives for the factory
// 3.6.0.5 flash.
const siContainer3605 = "ebb4c35d715f97d616e58297f82c657749a904304361ea6f2d709889421de4fa"

// siStartup is bytes 16 to 21 and 24 to 39 of an SI application. The factory
// applications and the builds of the SDK have them in common.
var siStartup = []byte{
	0xd8, 0xe8, 0x07, 0x00, 0xc0, 0xff,
	0xe3, 0x01, 0xc1, 0xff, 0x00, 0x00, 0x80, 0x00, 0xc2, 0xff, 0x00, 0x00, 0x00, 0x00, 0xa2, 0xa2,
}

func siArea(flash []byte) []byte {
	return UFWRegion(flash[siBootSize:SIFlashSize-16], 0x5f0f, 0)
}

// siApplicationByte tells whether the byte at offset i of the decoded area
// depends on the application: the application itself, its checksum, the
// checksum of the area and the checksums of the two directory entries that
// hold them.
func siApplicationByte(i int) bool {
	return i < 4 || (i >= 32 && i < 36) || (i >= siDirSize && i < siCustomCfg)
}

// siContainerDigest is the SHA-256 of a flash image without the bytes that
// depend on the application.
func siContainerDigest(flash []byte) string {
	a := siArea(flash)
	for i := range a {
		if siApplicationByte(i) {
			a[i] = 0
		}
	}

	h := sha256.New()
	h.Write(flash[:siBootSize])
	h.Write(a)
	h.Write(flash[SIFlashSize-16:])

	return fmt.Sprintf("%x", h.Sum(nil))
}

// SIFactoryContainer tells whether flash, the first SIFlashSize bytes of the
// chip, is factory 3.6.0.5 in everything but the application. The factory
// image itself is one too.
func SIFactoryContainer(flash []byte) bool {
	return len(flash) == SIFlashSize && siContainerDigest(flash) == siContainer3605
}

// CheckSIApplication tells whether app can be written as a custom SI
// application: it has the size and the first instructions of one. The code
// itself cannot be checked, and an application that does not start leaves the
// chip unreachable.
func CheckSIApplication(app []byte) error {
	if len(app) == 0 || len(app) > siCustomAppSize {
		return fmt.Errorf("a custom SI application has 1 to %d bytes, got %d", siCustomAppSize, len(app))
	}

	// Every application built with the BR23 SDK starts with the same code,
	// which sets up the stack before anything else.
	if !hasSIStartup(app) {
		return errors.New("the file does not start like a BR23 application")
	}

	if siAppVersion(app) != 0 {
		return errors.New("this is the application of a factory SI image; write the factory .ufw instead")
	}

	if img, err := parseFactoryFormat(app); err == nil {
		return fmt.Errorf("this is an image for %s, not an SI application", img.Target)
	}

	return nil
}

func hasSIStartup(app []byte) bool {
	return len(app) >= 40 && bytes.Equal(app[16:22], siStartup[:6]) && bytes.Equal(app[24:40], siStartup[6:])
}

// SICustomFlash returns flash with app as its application. flash has to be a
// factory 3.6.0.5 container.
func SICustomFlash(flash, app []byte) ([]byte, error) {
	if err := CheckSIApplication(app); err != nil {
		return nil, err
	}

	if !SIFactoryContainer(flash) {
		return nil, errors.New("the flash is not factory SI 3.6.0.5 outside the application")
	}

	a := siArea(flash)
	copy(a[siDirSize:siCustomCfg], bytes.Repeat([]byte{0xff}, siCustomAppSize))
	copy(a[siDirSize:], app)

	// The entry of the application, then the first entry, which covers it.
	le.PutUint16(a[34:], UFWCRC(a[siDirSize:siCustomCfg]))
	le.PutUint16(a[32:], UFWCRC(a[34:64]))
	le.PutUint16(a[2:], UFWCRC(a[32:siCustomArea]))
	le.PutUint16(a, UFWCRC(a[2:32]))

	out := bytes.Clone(flash)
	copy(out[siBootSize:], UFWRegion(a, 0x5f0f, 0))

	if err := checkSICustomArea(out); err != nil || !SIFactoryContainer(out) {
		return nil, fmt.Errorf("the custom SI flash failed verification: %v", err)
	}

	return out, nil
}

// checkSICustomArea verifies the checksums of the directory, the application
// and cfg_tool.bin in a flash image with the factory 3.6.0.5 layout.
func checkSICustomArea(flash []byte) error {
	if len(flash) != SIFlashSize {
		return errors.New("unexpected SI flash image size")
	}

	a := siArea(flash)
	for off := 0; off < siDirSize; off += 32 {
		if le.Uint16(a[off:]) != UFWCRC(a[off+2:off+32]) {
			return errors.New("SI directory entry checksum mismatch")
		}
	}

	if le.Uint32(a[8:]) != siCustomArea || le.Uint32(a[36:]) != siDirSize || le.Uint32(a[40:]) != siCustomAppSize ||
		le.Uint32(a[68:]) != siCustomCfg || le.Uint32(a[72:]) != siCfgSize {
		return errors.New("SI directory does not have the factory 3.6.0.5 layout")
	}

	if UFWCRC(a[32:siCustomArea]) != le.Uint16(a[2:]) ||
		UFWCRC(a[siDirSize:siCustomCfg]) != le.Uint16(a[34:]) ||
		UFWCRC(a[siCustomCfg:siCustomArea]) != le.Uint16(a[66:]) {
		return errors.New("SI application, area or cfg_tool checksum mismatch")
	}

	return nil
}
