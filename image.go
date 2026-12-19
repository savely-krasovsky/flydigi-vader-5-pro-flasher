package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
)

type target string

const (
	rf       target = "rf"
	dongle   target = "dongle"
	slotSize        = 64 * 1024
)

var le = binary.LittleEndian

type image struct {
	target target
	data   []byte
	crc    uint32
	digest [32]byte
}

func readImage(path string) (*image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}

	if !st.Mode().IsRegular() {
		return nil, errors.New("expected a regular firmware file")
	}

	b, err := io.ReadAll(io.LimitReader(f, slotSize+1))
	if err != nil {
		return nil, err
	}

	return parseImage(b)
}

// The F5 has two B80 targets with the same boot marker, VID and PID.
// Check the actual descriptors in the compiled image, independent of its name.
func otaDescriptor(t target) []byte {
	page := byte(0xef)
	if t == dongle {
		page = 0xee
	}

	return []byte{
		0x06, page, 0xff, 0x09, 0x00, 0xa1, 0x01, 0x85, 0x05, 0x15, 0x00,
		0x26, 0xff, 0x00, 0x95, 0x3f, 0x75, 0x08, 0x09, 0x01, 0x81, 0x02,
		0x09, 0x02, 0x91, 0x02, 0x09, 0x03, 0xb1, 0x02, 0xc0,
	}
}

var f5Device = []byte{18, 1, 0, 2, 0, 0, 0, 8, 0xd7, 0x37, 0x01, 0x24}
var f5Config = []byte{0x06, 0xa0, 0xff, 0x09, 1, 0xa1, 1, 0x09, 3, 0x15, 0, 0x26, 0xff, 0, 0x75, 8, 0x95, 32, 0x81, 2, 0x09, 5, 0x15, 0, 0x26, 0xff, 0, 0x75, 8, 0x95, 32, 0x91, 2, 0xc0}

func parseImage(b []byte) (*image, error) {
	if len(b) < 36 || len(b) > slotSize || len(b)%16 != 4 {
		return nil, fmt.Errorf("invalid F5 image size %d (maximum %d bytes)", len(b), slotSize)
	}

	if string(b[6:12]) != "\x5d\x02KNLT" || le.Uint32(b[24:]) != uint32(len(b)) {
		return nil, errors.New("invalid Telink KNLT marker or image length")
	}
	// B80 cstartup_flash.S encodes the RAM code length in 16-byte units,
	// rounded up to a 256-byte boundary. Reject OTP and DUT test builds.
	boot := le.Uint32(b[12:])

	ram := int(boot&0xffff) * 16
	if boot>>16 != 0x88 || ram == 0 || ram%256 != 0 || ram >= len(b)-4 || ram >= 0x4000 ||
		le.Uint32(b[20:]) != 0x8278 {
		return nil, errors.New("invalid B80 flash boot parameters")
	}

	payload := b[:len(b)-4]

	crc := le.Uint32(b[len(b)-4:])
	if ^crc32.ChecksumIEEE(payload) != crc {
		return nil, errors.New("image CRC-32 mismatch")
	}

	if !bytes.Contains(payload, f5Device) || !bytes.Contains(payload, f5Config) {
		return nil, errors.New("missing expected F5 USB descriptors")
	}

	wired := bytes.Count(payload, otaDescriptor(rf))

	receivers := bytes.Count(payload, otaDescriptor(dongle))
	if wired+receivers != 1 {
		return nil, errors.New("missing or ambiguous FFEF/FFEE OTA descriptor")
	}
	// The second slot starts at 0x10000. Pairing/settings sectors begin
	// at 0x1a000 on the radio and 0x1f000 on the receiver.
	kind, limit := rf, 0xa000
	if receivers == 1 {
		kind, limit = dongle, 0xf000
	}

	if len(b) > limit {
		return nil, fmt.Errorf("%s image overlaps persistent data (limit %d bytes)", kind, limit)
	}

	return &image{kind, b, crc, sha256.Sum256(b)}, nil
}
