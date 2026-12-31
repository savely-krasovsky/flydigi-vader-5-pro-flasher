package firmware

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
)

const (
	siBootSize = 0x3000
	siDirSize  = 6 * 32
	siCfgSize  = 880
)

// The application identifies which boot code, configuration and blimit
// belong together. Recheck the entire result against factorySI before use.
func siAppVersion(app []byte) uint16 {
	switch fmt.Sprintf("%x", sha256.Sum256(app)) {
	case "c9d26b30844682b0d77976fd76dedf797d8ebc719caa2b16b51c5794217bc2a7":
		return SI3518
	case "a567adda45609308eb4a190b43fc5af1f61669362ddbbd1b10dcc2b72cf9b62c":
		return SI3605
	}

	return 0
}

// SIComponents returns only the vendor inputs needed to rebuild a UFW.
// No app, directory, flash marker or device settings are bundled.
func SIComponents(img *Image) (map[string][]byte, error) {
	parts, err := verifiedSIParts(img)
	if err != nil {
		return nil, err
	}

	flash := parts[0]
	area := UFWRegion(flash[siBootSize:SIFlashSize-16], 0x5f0f, 0)

	cfg := int(le.Uint32(area[68:]))
	if cfg < siDirSize || cfg > len(area)-siCfgSize || le.Uint32(area[72:]) != siCfgSize ||
		siAppVersion(area[siDirSize:cfg]) != SIVersion(img) {
		return nil, errors.New("unexpected factory SI application layout")
	}

	prefix := fmt.Sprintf("%04x-", SIVersion(img))

	return map[string][]byte{
		prefix + "boot.bin":       bytes.Clone(flash[:siBootSize]),
		prefix + "isd_config.ini": parts[2],
		prefix + "blimit.bin":     parts[5],
		"ota.bin":                 parts[3],
		"script.ver":              parts[4],
		"tail.bin":                parts[6],
		"cfg_tool.bin":            bytes.Clone(area[cfg : cfg+siCfgSize]),
	}, nil
}

// PackSI rebuilds an exact factory UFW without a controller or the vendor tools.
func PackSI(path string, files map[string][]byte) (*Image, error) {
	app, err := readImageFile(path)
	if err != nil {
		return nil, err
	}

	return packSI(app, files)
}

func packSI(app []byte, files map[string][]byte) (*Image, error) {
	version := siAppVersion(app)
	if version == 0 {
		return nil, errors.New("pack-si requires the exact factory SI 3.5.1.8 or 3.6.0.5 application")
	}

	prefix := fmt.Sprintf("%04x-", version)

	boot, cfg := files[prefix+"boot.bin"], files["cfg_tool.bin"]
	if len(boot) != siBootSize || len(cfg) != siCfgSize {
		return nil, fmt.Errorf("missing or invalid components for SI %s", FormatVersion(version))
	}

	parts := ufwParts{
		buildSIFlash(boot, app, cfg), nil, files[prefix+"isd_config.ini"], files["ota.bin"],
		files["script.ver"], files[prefix+"blimit.bin"], files["tail.bin"],
	}
	if len(parts[6]) != 64 {
		return nil, errors.New("missing or invalid SI tail.bin")
	}

	img, err := parseSI(buildUFW(parts))
	if err != nil {
		return nil, fmt.Errorf("rebuilt factory SI %s failed verification: %w", FormatVersion(version), err)
	}

	return img, nil
}

// Both versions have the same directory. cfg_tool.bin follows the application
// immediately, so its offset and the area length differ between versions.
func buildSIFlash(boot, app, cfg []byte) []byte {
	cfgOffset := siDirSize + len(app)
	area := bytes.Repeat([]byte{0xff}, cfgOffset+len(cfg))
	copy(area[siDirSize:], app)
	copy(area[cfgOffset:], cfg)

	files := [...]struct {
		name           string
		offset, length int
		flags, align   byte
		last, dataCRC  uint16
	}{
		{"app_area_head", 0x1e000c0, len(area), 0x83, 0xff, 1, 0},
		{"app.bin", siDirSize, len(app), 0x82, 0xff, 0, UFWCRC(app)},
		{"cfg_tool.bin", cfgOffset, len(cfg), 0x82, 0xff, 0, UFWCRC(cfg)},
		{"VM", 0x7c000, 8192, 0x12, 0x81, 0, 0x0101},
		{"PRCT", 0, SIFlashSize, 0x92, 0x82, 0, 0xffff},
		{"BTIF", 0x7e000, 4096, 0x92, 0x81, 1, 0xffff},
	}

	// The first record covers all other records and both files, so write it last.
	for i := len(files) - 1; i >= 0; i-- {
		file := files[i]
		entry := area[i*32 : (i+1)*32]
		le.PutUint32(entry[4:], uint32(file.offset))
		le.PutUint32(entry[8:], uint32(file.length))
		entry[12], entry[13] = file.flags, file.align
		le.PutUint16(entry[14:], file.last)
		copy(entry[16:], file.name+"\x00")

		switch file.name {
		case "app_area_head":
			file.dataCRC = UFWCRC(area[32:])
		case "VM":
			le.PutUint32(entry[28:], uint32(file.length))
		case "PRCT":
			copy(entry[28:], "CODE")
		case "BTIF":
			copy(entry[28:], "AUTO")
		}

		le.PutUint16(entry[2:], file.dataCRC)
		le.PutUint16(entry, UFWCRC(entry[2:]))
	}

	flash := bytes.Repeat([]byte{0xff}, SIFlashSize)
	copy(flash, boot)
	copy(flash[siBootSize:], UFWRegion(area, 0x5f0f, 0))

	return flash
}

func sealUFWHeader(b, h []byte) {
	le.PutUint16(h[2:], UFWCRC(b[ufwHeaderSize:ufwHeaderSize+ufwEntries*ufwEntrySize]))
	le.PutUint16(h, UFWCRC(h[2:]))
	copy(b, ufwDecode(h))
}

// buildUFW serializes the seven SI file bodies in factory order. Only the
// envelope, alignment padding and record checksums are generated here.
func buildUFW(parts ufwParts) []byte {
	b := bytes.Repeat([]byte{0xff}, ufwDataOffset)
	seed := ufwTailSeed(parts[ufwEntries-1][:32])

	for i, file := range ufwFiles {
		body := parts[i]
		off := uint32(len(b))
		block := bytes.Repeat([]byte{0xff}, (len(body)+31)&^31)
		copy(block, body)

		row := make([]byte, ufwEntrySize)
		le.PutUint16(row, file.typ)
		le.PutUint16(row[2:], uint16(i))
		le.PutUint16(row[4:], UFWCRC(body))
		le.PutUint32(row[8:], off)
		le.PutUint32(row[12:], uint32(len(body)))
		le.PutUint32(row[16:], uint32(len(block)))
		copy(row[64:], file.name)

		if file.masked {
			le.PutUint32(row[24:], uint32(len(block)))
			block = UFWRegion(block, seed, off)
		}

		copy(b[ufwHeaderSize+i*ufwEntrySize:], ufwDecode(row))
		b = append(b, block...)
	}

	h := make([]byte, ufwHeaderSize)
	le.PutUint32(h[4:], uint32(len(b)))
	le.PutUint16(h[8:], uint16(ufwEntries))
	copy(h[10:16], []byte{4, 0, 0, 2, 0, 0}) // Same in the 3518 and 3605 headers.
	copy(h[16:], "AC695X")
	sealUFWHeader(b, h)

	return b
}
