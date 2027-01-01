package firmware

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
)

// A custom SI image is the factory 3.6.0.5 container with another
// application. The directory keeps the factory offsets and lengths, so a
// shorter application is padded, and only the application bytes and the two
// checksums over them differ. Nothing else about such an image was tested on
// a controller, which is why only the developer commands take one.
const (
	siCustomAppSize = 217948
	siCustomCfg     = siDirSize + siCustomAppSize
	siCustomArea    = siCustomCfg + siCfgSize
)

// PackSICustom puts an application that is not a factory one into the factory
// 3.6.0.5 container. files holds the vendor components of that version.
func PackSICustom(path string, files map[string][]byte) (*Image, error) {
	app, err := readImageFile(path)
	if err != nil {
		return nil, err
	}

	return packSICustom(app, files)
}

func packSICustom(app []byte, files map[string][]byte) (*Image, error) {
	if len(app) == 0 || len(app) > siCustomAppSize {
		return nil, fmt.Errorf("a custom SI application has 1 to %d bytes, got %d", siCustomAppSize, len(app))
	}

	if siAppVersion(app) != 0 {
		return nil, errors.New("this is a factory SI application; pack it without --custom")
	}

	prefix := fmt.Sprintf("%04x-", SI3605)

	boot, cfg := files[prefix+"boot.bin"], files["cfg_tool.bin"]
	if len(boot) != siBootSize || len(cfg) != siCfgSize || len(files["tail.bin"]) != 64 {
		return nil, errors.New("missing or invalid components of SI 3.6.0.5")
	}

	padded := bytes.Repeat([]byte{0xff}, siCustomAppSize)
	copy(padded, app)

	b := buildUFW(ufwParts{
		buildSIFlash(boot, padded, cfg), nil, files[prefix+"isd_config.ini"], files["ota.bin"],
		files["script.ver"], files[prefix+"blimit.bin"], files["tail.bin"],
	})

	parts, err := parseUFW(b)
	if err != nil {
		return nil, fmt.Errorf("the packed custom SI failed verification: %w", err)
	}

	if err := checkSICustomArea(parts[0]); err != nil {
		return nil, fmt.Errorf("the packed custom SI failed verification: %w", err)
	}

	return &Image{SI, b, crcMPEG2(parts[0]), sha256.Sum256(b), false}, nil
}

func siArea(flash []byte) []byte {
	return UFWRegion(flash[siBootSize:SIFlashSize-16], 0x5f0f, 0)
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

// ReadSICustom reads a custom SI image and compares it with reference, the
// factory 3.6.0.5 UFW. Everything but the application and the two checksums
// over it has to be the factory's.
func ReadSICustom(path string, reference *Image) (*Image, error) {
	b, err := readImageFile(path)
	if err != nil {
		return nil, err
	}

	return parseSICustom(b, reference)
}

func parseSICustom(b []byte, reference *Image) (*Image, error) {
	if reference == nil || reference.Target != SI || SIVersion(reference) != SI3605 {
		return nil, errors.New("a custom SI image is checked against the factory SI 3.6.0.5 UFW")
	}

	ref, err := verifiedSIParts(reference)
	if err != nil {
		return nil, err
	}

	parts, err := parseUFW(b)
	if err != nil {
		return nil, err
	}

	for i := 1; i < ufwEntries; i++ {
		if !bytes.Equal(parts[i], ref[i]) {
			return nil, fmt.Errorf("%s of the custom SI image differs from factory 3.6.0.5", ufwFiles[i].name)
		}
	}

	flash, stock := parts[0], ref[0]
	if err := checkSICustomArea(flash); err != nil {
		return nil, err
	}

	if !bytes.Equal(flash[:siBootSize], stock[:siBootSize]) ||
		!bytes.Equal(flash[SIFlashSize-16:], stock[SIFlashSize-16:]) {
		return nil, errors.New("the boot code or the end of the custom SI image differs from factory 3.6.0.5")
	}

	a, r := siArea(flash), siArea(stock)
	for i := range a {
		// The checksums of the area and of the application.
		if a[i] == r[i] || i < 4 || (i >= 32 && i < 36) || (i >= siDirSize && i < siCustomCfg) {
			continue
		}

		return nil, fmt.Errorf(
			"the custom SI image differs from factory 3.6.0.5 outside the application, at flash offset %#x",
			siBootSize+i,
		)
	}

	if bytes.Equal(a, r) {
		return nil, errors.New("this is the factory SI 3.6.0.5 image, not a custom one")
	}

	return &Image{SI, b, crcMPEG2(flash), sha256.Sum256(b), false}, nil
}

// SICustomPayload is SIPayload for a custom image: the factory payload with
// the application area of img. img comes from ReadSICustom with the same
// reference.
func SICustomPayload(img, reference *Image) ([]byte, error) {
	if img == nil || sha256.Sum256(img.Data) != img.Digest {
		return nil, errors.New("not a checked custom SI image")
	}

	if _, err := parseSICustom(img.Data, reference); err != nil {
		return nil, err
	}

	payload, err := SIPayload(reference)
	if err != nil {
		return nil, err
	}

	parts, err := parseUFW(img.Data)
	if err != nil {
		return nil, err
	}

	copy(payload[siBootSize:SIFlashSize-16], parts[0][siBootSize:SIFlashSize-16])

	return payload, nil
}
