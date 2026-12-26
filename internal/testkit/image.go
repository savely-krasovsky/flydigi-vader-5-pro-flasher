package testkit

import (
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
)

// USB descriptors and markers that identify an F5 image.
var (
	kitDevice = []byte{18, 1, 0, 2, 0, 0, 0, 8, 0xd7, 0x37, 0x01, 0x24}
	kitConfig = []byte{0x06, 0xa0, 0xff, 0x09, 1, 0xa1, 1, 0x09, 3, 0x15, 0, 0x26, 0xff, 0, 0x75, 8, 0x95, 32, 0x81, 2, 0x09, 5, 0x15, 0, 0x26, 0xff, 0, 0x75, 8, 0x95, 32, 0x91, 2, 0xc0}
	kitOTA    = []byte{
		0x06, 0xef, 0xff, 0x09, 0x00, 0xa1, 0x01, 0x85, 0x05, 0x15, 0x00,
		0x26, 0xff, 0x00, 0x95, 0x3f, 0x75, 0x08, 0x09, 0x01, 0x81, 0x02,
		0x09, 0x02, 0x91, 0x02, 0x09, 0x03, 0xb1, 0x02, 0xc0,
	}

	kitLoaderDevice = []byte{18, 1, 0, 2, 0, 0, 0, 64, 0x83, 0x04, 0x20, 0x57, 0, 2, 1, 2, 3, 1}
	kitLoaderConfig = []byte{
		9, 2, 27, 0, 1, 1, 0, 0xc0, 0,
		9, 4, 0, 0, 0, 3, 0, 0, 0,
		9, 0x21, 0x10, 1, 0, 1, 0x22, 103, 0,
	}
)

func kitLoaderDescriptor() []byte {
	b := []byte{0x06, 0xff, 0x00, 0x09, 1, 0xa1, 1}

	for i, size := range []byte{8, 62, 12, 4, 4} {
		id := byte(i + 1)
		b = append(b, 0x85, id, 0x09, id, 0x15, 0, 0x26, 0xff, 0, 0x75, 8, 0x95, size, 0x85, id, 0x09, id, 0xb1, 0x82)
	}

	return append(b, 0xc0)
}

// TelinkImage is an rf or dongle image. It is synthetic, never bootable.
func TelinkImage(kind string, n int) []byte {
	b := make([]byte, n)
	copy(b[6:], "\x5d\x02KNLT")
	binary.LittleEndian.PutUint32(b[12:], 0x00880010)
	binary.LittleEndian.PutUint32(b[20:], 0x8278)
	binary.LittleEndian.PutUint32(b[24:], uint32(n))
	copy(b[40:], kitDevice)
	copy(b[70:], kitConfig)
	copy(b[120:], kitOTA)

	if kind == "dongle" {
		b[121] = 0xee
	}

	SealTelink(b)

	return b
}

// SealTelink updates the CRC after a change.
func SealTelink(b []byte) {
	binary.LittleEndian.PutUint32(b[len(b)-4:], ^crc32.ChecksumIEEE(b[:len(b)-4]))
}

// MainImage is a Main image. It is synthetic, never bootable.
func MainImage(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*37 + 11)
	}

	binary.LittleEndian.PutUint32(b, 0x2000a930)
	binary.LittleEndian.PutUint32(b[4:], kitMainBase+0x101)

	at := 0x200
	for _, p := range [][]byte{[]byte("f5.device_id_for_ip\x00"), kitLoaderDescriptor(), kitLoaderConfig, kitLoaderDevice} {
		at += copy(b[at:], p)
	}

	return b
}

// SIDigest is the SHA-256 of a factory SI container.
func SIDigest(version uint16) [32]byte {
	b, err := hex.DecodeString(map[uint16]string{
		0x3518: "b9463b4cd73bd364144fb98997816bb52f134b8da03df2115d47f106de910005",
		0x3605: "4634d9594dbea7ed1bd981a791489e8c4352279842f86e84f60c336662eccb53",
	}[version])
	if err != nil {
		panic(err)
	}

	return [32]byte(b)
}
