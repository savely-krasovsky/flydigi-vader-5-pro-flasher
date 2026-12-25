package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
)

const (
	siChip        target = "si"
	ufwHeaderSize        = 64
	ufwEntrySize         = 80
	ufwEntries           = 7
	ufwLimit             = 1024 * 1024
	siFlashSize          = 233472
)

// Only exact factory containers are accepted until all UFW entry types and
// the vendor's SI update exchange have been independently validated.
var factorySI = map[string]uint16{
	"b9463b4cd73bd364144fb98997816bb52f134b8da03df2115d47f106de910005": 0x3518,
	"4634d9594dbea7ed1bd981a791489e8c4352279842f86e84f60c336662eccb53": 0x3605,
}

// UFW container and new firmware layout reference:
// https://github.com/kagaimiq/jl-misctools/tree/main/firmware (MIT)
// https://kagaimiq.github.io/jielie/datafmt/newfw.html
// Header and individual table records use independent 16-bit streams.
func ufwDecode(b []byte) []byte {
	return jlScramble(b, 0xffff)
}

func jlScramble(b []byte, key uint16) []byte {
	out := bytes.Clone(b)

	for i := range out {
		out[i] ^= byte(key)
		high := key&0x8000 != 0
		key <<= 1

		if high {
			key ^= 0x1021
		}
	}

	return out
}

func ufwCRC(b []byte) uint16 {
	var crc uint16

	for _, x := range b {
		crc ^= uint16(x) << 8
		for range 8 {
			high := crc&0x8000 != 0
			crc <<= 1

			if high {
				crc ^= 0x1021
			}
		}
	}

	return crc
}

func validUFWHeader(b []byte) bool {
	if len(b) < ufwHeaderSize {
		return false
	}

	h := ufwDecode(b[:ufwHeaderSize])

	return le.Uint16(h) == ufwCRC(h[2:]) &&
		string(bytes.TrimRight(h[16:], "\x00")) == "AC695X"
}

// UFW metadata regions use 32-byte streams seeded by the tail descriptor and
// absolute file offset. Both the independently derived algorithm and CRCs
// for the three scrambled entries were checked against both factory UFWs.
func ufwTailSeed(descriptor []byte) uint16 {
	var threshold byte
	for _, v := range descriptor[:16] {
		threshold += v
	}

	switch {
	case threshold <= 0x10:
		threshold = 0x55
	case threshold > 0xe0:
		threshold = 0xaa
	}

	var seed uint16

	for i := range 16 {
		if descriptor[15-i]^descriptor[16+i] < threshold {
			seed |= 1 << i
		}
	}

	return seed
}

func ufwRegion(b []byte, seed uint16, offset uint32) []byte {
	out := make([]byte, len(b))
	for i := 0; i < len(b); i += 32 {
		n := min(32, len(b)-i)
		copy(out[i:], jlScramble(b[i:i+n], seed^uint16((offset+uint32(i))>>2)))
	}

	return out
}

// parseUFW verifies the container and every entry's CRC independently of
// the exact-file allowlist.
func parseUFW(b []byte) ([]byte, error) {
	if len(b) < ufwHeaderSize+ufwEntries*ufwEntrySize || len(b) > ufwLimit || !validUFWHeader(b) {
		return nil, errors.New("invalid SI UFW header or chip family")
	}

	h := ufwDecode(b[:ufwHeaderSize])
	if le.Uint32(h[4:]) != uint32(len(b)) || le.Uint16(h[8:]) != ufwEntries {
		return nil, errors.New("invalid SI UFW length or entry count")
	}

	table := b[ufwHeaderSize : ufwHeaderSize+ufwEntries*ufwEntrySize]
	if ufwCRC(table) != le.Uint16(h[2:]) {
		return nil, errors.New("invalid SI UFW entry table CRC")
	}

	types := [...]uint16{0, 2, 52, 100, 251, 161, 255}
	names := [...]string{"flash.bin", "info.log", "isd_config.ini", "ota.bin", "script.ver", "blimit.bin", "tail.bin"}

	tail := b[len(b)-64:]
	if ufwCRC(tail[:32]) != le.Uint16(tail[32:]) {
		return nil, errors.New("invalid SI UFW tail descriptor CRC")
	}

	seed := ufwTailSeed(tail[:32])

	var flash []byte

	end := uint64(1024)

	for i, typ := range types {
		row := ufwDecode(table[i*ufwEntrySize : (i+1)*ufwEntrySize])
		off, n, padded := uint64(le.Uint32(row[8:])), uint64(le.Uint32(row[12:])), uint64(le.Uint32(row[16:]))
		name := string(bytes.TrimRight(row[64:], "\x00"))

		if le.Uint16(row) != typ || le.Uint16(row[2:]) != uint16(i) || name != names[i] {
			return nil, errors.New("unexpected SI UFW entry identity")
		}

		// All ranges are contiguous after the 1024-byte container header.
		// Check widened arithmetic before slicing, including padding.
		if off != end || n > padded || off+padded > uint64(len(b)) || (i != 1 && n == 0) {
			return nil, errors.New("invalid SI UFW entry range")
		}

		end = off + padded
		body := b[off : off+n]
		regionOff, regionLen := uint64(le.Uint32(row[20:])), uint64(le.Uint32(row[24:]))
		masked := i == 2 || i == 4 || i == 5

		if regionOff != 0 || (masked && regionLen != padded) || (!masked && regionLen != 0) {
			return nil, errors.New("unexpected SI UFW metadata scrambling range")
		}

		if masked {
			body = ufwRegion(b[off:end], seed, uint32(off))[:n]
		}

		if ufwCRC(body) != le.Uint16(row[4:]) {
			return nil, fmt.Errorf("invalid SI UFW %s CRC", name)
		}

		if i == 6 && (n != 64 || padded != 64) {
			return nil, errors.New("unexpected SI UFW tail size")
		}

		if i == 0 {
			flash = body
		}
	}

	if end != uint64(len(b)) || len(flash) != siFlashSize {
		return nil, errors.New("unexpected SI UFW flash image size")
	}

	// Product/version bytes stay clear in the original flash header. The
	// decoded header is used only for CRC and flash geometry.
	fh := ufwDecode(flash[:32])
	if le.Uint16(fh) != ufwCRC(fh[2:]) || le.Uint32(fh[8:]) != 520192 ||
		!bytes.Equal(flash[16:28], []byte("FG_F500_0082")) {
		return nil, errors.New("not a supported Vader 5 Pro SI flash image")
	}

	return flash, nil
}

func parseSI(b []byte) (*image, error) {
	flash, err := parseUFW(b)
	if err != nil {
		return nil, err
	}

	digest := sha256.Sum256(b)
	if _, ok := factorySI[fmt.Sprintf("%x", digest)]; !ok {
		return nil, errors.New("SI UFW is not a verified factory image (SHA-256)")
	}

	return &image{siChip, b, crcMPEG2(flash), digest, false}, nil
}

// Reconstruct the verified factory 3605 sector payload offline. The official
// updater replaces the final 16 bytes with its format/version/mode marker
// and the CRC fields from the authenticated blimit metadata. This is not a
// generic/custom image policy: only the exact factory images are accepted.
func siFactoryPayload(img *image) ([]byte, error) {
	if img == nil || img.target != siChip || siVersion(img) == 0 || sha256.Sum256(img.data) != img.digest {
		return nil, errors.New("only an exact verified SI factory payload may be reconstructed")
	}

	flash, err := parseUFW(img.data)
	if err != nil {
		return nil, err
	}

	b := img.data
	entry := ufwDecode(b[ufwHeaderSize+5*ufwEntrySize : ufwHeaderSize+6*ufwEntrySize])

	off, n, padded := le.Uint32(entry[8:]), le.Uint32(entry[12:]), le.Uint32(entry[16:])
	if n != 144 || padded != 160 {
		return nil, errors.New("unexpected SI blimit size")
	}

	seed := ufwTailSeed(b[len(b)-64 : len(b)-32])
	limit := ufwRegion(b[off:off+padded], seed, off)[:n]
	internal := jlScramble(limit, le.Uint16(limit[14:16]))
	copy(internal[14:16], limit[14:16])

	if ufwCRC(internal[12:]) != le.Uint16(internal[10:]) || internal[30]&4 == 0 {
		return nil, errors.New("invalid SI blimit internal CRC or mode")
	}

	payload := bytes.Clone(flash)

	marker := payload[len(payload)-16:]
	if !bytes.Equal(marker, bytes.Repeat([]byte{0xff}, 16)) {
		return nil, errors.New("unexpected existing SI final marker")
	}

	copy(marker[:6], "dll\x0011")
	marker[6] = 0 // factory update mode as reconstructed from the trace.
	copy(marker[8:12], internal[24:28])
	copy(marker[12:14], internal[28:30])

	return payload, nil
}

func siVersion(img *image) uint16 {
	return factorySI[fmt.Sprintf("%x", img.digest)]
}

// Keep dry-run and the integrated native writer on the same supported transition.
func checkSITransition(id identity, img *image) error {
	want := siVersion(img)
	if want == 0 {
		return errors.New("unverified SI image")
	}

	if siOppositeVersion(want) == 0 || id.main != 0x7154 || id.si != siOppositeVersion(want) || id.version != 0x1048 {
		return fmt.Errorf("untested SI transition: Main %s, SI %s -> %s, RF %s", version(id.main), version(id.si), version(want), version(id.version))
	}

	return nil
}
