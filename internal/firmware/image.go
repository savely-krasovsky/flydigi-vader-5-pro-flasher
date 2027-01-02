package firmware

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

// Target is a chip that an image is made for.
type Target string

const (
	RF       Target = "rf"
	Dongle   Target = "dongle"
	Main     Target = "main"
	slotSize        = 64 * 1024

	// The Main firmware runs at MainBase. The spare slot starts at 0x08040000.
	MainBase  = 0x08005000
	MainLimit = 0x3b000
)

// Connection is the USB attachment that can update the target.
func (t Target) Connection() Target {
	if t == Main || t == SI {
		return RF
	}

	return t
}

var le = binary.LittleEndian

// Image is a checked firmware image.
type Image struct {
	Target Target
	Data   []byte
	CRC    uint32
	Digest [32]byte
	Legacy bool
	// Custom marks an SI application that replaces the one of the factory
	// image. Only its size and its first instructions are checked.
	Custom bool
}

// Describe names the chip, the size and the kind of the image.
func (img *Image) Describe() string {
	s := fmt.Sprintf("%s, %d bytes", img.Target, len(img.Data))

	switch {
	case img.Custom:
		return s + ", custom application; only its size and first instructions were checked, not whether it starts"
	case img.Target == SI:
		return s + ", factory " + FormatVersion(SIVersion(img))
	case img.Legacy:
		return s + fmt.Sprintf(", factory 7.1.5.4, CRC %08x", img.CRC)
	}

	return s + fmt.Sprintf(", CRC %08x", img.CRC)
}

// Read reads and checks an image file.
func Read(path string) (*Image, error) {
	b, err := readImageFile(path)
	if err != nil {
		return nil, err
	}

	return Parse(b)
}

func readImageFile(path string) ([]byte, error) {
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

	return io.ReadAll(io.LimitReader(f, ufwLimit+1))
}

// The F5 has two B80 targets with the same boot marker, VID and PID.
// Check the actual descriptors in the compiled image, independent of its name.
func otaDescriptor(t Target) []byte {
	page := byte(0xef)
	if t == Dongle {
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

// The settings key is specific to the F5. Other Flydigi controllers use the
// same loader, and older F5 releases lack that key. The official 7.1.5.4
// factory image is accepted only by its pinned SHA-256.
var f5Main = []byte("f5.device_id_for_ip\x00")

// legacyMainDigests lists official factory Main images that predate the F5
// settings key but carry the same verified Main USB loader.
var legacyMainDigests = map[string]string{
	"3b81a4ad188da14afd97384dae24f5bbd1e1434468a850ec5555eaf1fa3c637d": "7.1.5.4",
}

// Parse detects the target of an image and checks it.
func Parse(b []byte) (*Image, error) {
	img, err := parseFactoryFormat(b)
	if err == nil {
		return img, nil
	}

	// What is no image of another chip may be an SI application.
	switch appErr := CheckSIApplication(b); {
	case appErr == nil:
		return &Image{Target: SI, Data: b, Digest: sha256.Sum256(b), Custom: true}, nil
	case hasSIStartup(b):
		return nil, appErr
	}

	return nil, err
}

// parseFactoryFormat checks an image in one of the formats Flydigi ships.
func parseFactoryFormat(b []byte) (*Image, error) {
	if validUFWHeader(b) {
		return parseSI(b)
	}

	// A Main image starts with the initial stack pointer in SRAM.
	if len(b) >= 12 && string(b[6:12]) != "\x5d\x02KNLT" && le.Uint32(b)>>16 == 0x2000 {
		return parseMain(b)
	}

	return parseTelink(b)
}

// parseMain checks a raw Cortex-M image. It carries no length or checksum.
func parseMain(b []byte) (*Image, error) {
	if len(b) > MainLimit || len(b)%2 != 0 {
		return nil, fmt.Errorf("invalid Main image size %d (even, maximum %d bytes)", len(b), MainLimit)
	}

	stack, reset := le.Uint32(b), le.Uint32(b[4:])
	if stack%4 != 0 || reset&1 == 0 || reset < MainBase+8 || reset >= MainBase+uint32(len(b)) {
		return nil, errors.New("invalid Main vector table")
	}

	digest := sha256.Sum256(b)
	legacy := false

	if !bytes.Contains(b, f5Main) {
		if _, ok := legacyMainDigests[fmt.Sprintf("%x", digest)]; !ok {
			return nil, errors.New("not a supported Vader 5 Pro Main image")
		}

		legacy = true
	}

	// Without its loader the installed image could not be updated again.
	for _, d := range [][]byte{LoaderDevice, LoaderConfig, LoaderDescriptor} {
		if !bytes.Contains(b, d) {
			return nil, errors.New("image has no Main USB loader")
		}
	}

	return &Image{Target: Main, Data: b, CRC: crcMPEG2(b), Digest: digest, Legacy: legacy}, nil
}

func parseTelink(b []byte) (*Image, error) {
	if len(b) < 36 || len(b) > slotSize || len(b)%16 != 4 {
		return nil, errors.New("the file is not a Main, radio, receiver or SI image of the Vader 5 Pro")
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

	wired := bytes.Count(payload, otaDescriptor(RF))

	receivers := bytes.Count(payload, otaDescriptor(Dongle))
	if wired+receivers != 1 {
		return nil, errors.New("missing or ambiguous FFEF/FFEE OTA descriptor")
	}
	// The second slot starts at 0x10000. Pairing/settings sectors begin
	// at 0x1a000 on the radio and 0x1f000 on the receiver.
	kind, limit := RF, 0xa000
	if receivers == 1 {
		kind, limit = Dongle, 0xf000
	}

	if len(b) > limit {
		return nil, fmt.Errorf("%s image overlaps persistent data (limit %d bytes)", kind, limit)
	}

	return &Image{Target: kind, Data: b, CRC: crc, Digest: sha256.Sum256(b)}, nil
}

// crcMPEG2 is the CRC that the boot code expects: not reflected, no final XOR.
func crcMPEG2(p []byte) uint32 {
	crc := uint32(0xffffffff)
	for _, b := range p {
		crc ^= uint32(b) << 24
		for range 8 {
			if crc>>31 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}

	return crc
}

func buildLoaderDescriptor() []byte {
	b := []byte{0x06, 0xff, 0x00, 0x09, 1, 0xa1, 1}

	for i, size := range []byte{8, 62, 12, 4, 4} {
		id := byte(i + 1)
		b = append(b, 0x85, id, 0x09, id, 0x15, 0, 0x26, 0xff, 0, 0x75, 8, 0x95, size, 0x85, id, 0x09, id, 0xb1, 0x82)
	}

	return append(b, 0xc0)
}

// USB descriptors of the loader. ST's 0483:5720 alone does not identify it.
var (
	LoaderDevice = []byte{18, 1, 0, 2, 0, 0, 0, 64, 0x83, 0x04, 0x20, 0x57, 0, 2, 1, 2, 3, 1}
	LoaderConfig = []byte{
		9, 2, 27, 0, 1, 1, 0, 0xc0, 0,
		9, 4, 0, 0, 0, 3, 0, 0, 0,
		9, 0x21, 0x10, 1, 0, 1, 0x22, 103, 0,
	}
	LoaderDescriptor = buildLoaderDescriptor()
)

// FormatVersion formats a BCD version such as 0x7228 as 7.2.2.8.
func FormatVersion(n uint16) string {
	return fmt.Sprintf("%x.%x.%x.%x", n>>12, (n>>8)&15, (n>>4)&15, n&15)
}
