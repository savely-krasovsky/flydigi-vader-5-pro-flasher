package si

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func TestOpenNORIdentityWhitelist(t *testing.T) {
	for _, tc := range []struct {
		name   string
		opcode [2]byte
		kind   byte
		id     uint32
		length int
		want   bool
	}{
		{"original batch", [2]byte{0xfc, 0x0a}, 3, 0xcd7113, 16, true},
		{"first batch", [2]byte{0xfc, 0x0a}, 3, 0xcd7013, 16, true},
		{"issue 8 chip", [2]byte{0xfc, 0x0a}, 3, 0x856013, 16, true},
		{"its neighboring ID", [2]byte{0xfc, 0x0a}, 3, 0x856113, 16, false},
		{"its vendor with another size", [2]byte{0xfc, 0x0a}, 3, 0x856014, 16, false},
		{"unverified neighboring ID", [2]byte{0xfc, 0x0a}, 3, 0xcd7213, 16, false},
		{"nonzero high byte", [2]byte{0xfc, 0x0a}, 3, 0x01cd7013, 16, false},
		{"wrong opcode", [2]byte{0xfc, 0x14}, 3, 0xcd7013, 16, false},
		{"wrong type", [2]byte{0xfc, 0x0a}, 2, 0xcd7113, 16, false},
		{"short reply", [2]byte{0xfc, 0x0a}, 3, 0xcd7013, 7, false},
		{"incorrect reply length", [2]byte{0xfc, 0x0a}, 3, 0xcd7013, 17, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := make([]byte, 17)
			copy(r[:2], tc.opcode[:])
			r[2] = tc.kind
			le.PutUint32(r[4:8], tc.id)

			err := validateNORIdentity(r[:tc.length])
			if (err == nil) != tc.want {
				t.Fatalf("NOR response acceptance %v, want %v: %v", err == nil, tc.want, err)
			}

			if tc.name == "unverified neighboring ID" && !strings.Contains(err.Error(), "1372cd00") {
				t.Fatal("missing actual ID diagnostic", err)
			}
		})
	}
}

func TestOpenReadUnverifiedLoaderNeverTouchesTransport(t *testing.T) {
	_, err := readPhysicalFlash(context.Background(), make([]byte, loaderSize), func(context.Context, bool, [16]byte, []byte) error {
		t.Fatal("unverified loader called transport")
		return nil
	})
	if err == nil {
		t.Fatal("unverified loader accepted")
	}
}

func TestOpenReadSimulation(t *testing.T) {
	path := os.Getenv("VADER5_OPEN_LOADER")
	if path == "" {
		t.Skip("local public loader fixture not provided")
	}

	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	mem := make([]byte, len(blob))

	for _, flashID := range []uint32{0xcd7113, 0xcd7013, 0x856013, 0xcd7213} {
		for _, injected := range []int{0, 1, 2, 45, 50, 2100} {
			n := 0
			phase := 0

			data, err := readPhysicalFlash(context.Background(), blob, func(_ context.Context, out bool, c [16]byte, b []byte) error {
				n++
				if n == injected {
					return errors.New("injected failure")
				}

				op := binary.BigEndian.Uint16(c[:2])
				a := binary.BigEndian.Uint32(c[2:6])

				switch op {
				case 0xfb06, 0xfd07:
					if phase != 0 || a < loaderAddress || a+512 > loaderAddress+uint32(len(blob)) || len(b) != 512 {
						t.Fatal("invalid loader RAM command")
					}

					offset := a - loaderAddress
					if out {
						copy(mem[offset:offset+512], b)
					} else {
						copy(b, mem[offset:offset+512])
					}
				case 0xfb08:
					if phase != 0 || !bytes.Equal(mem, blob) || out || a != loaderAddress {
						t.Fatal("unverified jump")
					}

					phase = 1
					b[0], b[1] = 0xfb, 0x08
				case 0xfc0a:
					b[0], b[1], b[2] = 0xfc, 0x0a, 3
					le.PutUint32(b[4:8], flashID)
				case 0xfc14:
					b[0], b[1] = 0xfc, 0x14
					binary.BigEndian.PutUint32(b[2:6], 256)
				case 0xfd05:
					if phase != 1 || out || a+256 > physicalFlashSize || len(b) != 256 {
						t.Fatal("out of range flash read")
					}

					for i := range b {
						b[i] = byte(a >> 8)
					}
				default:
					t.Fatalf("unexpected opcode %#x", op)
				}

				return nil
			})
			if flashID == 0xcd7213 && (injected == 0 || injected > 46) {
				if err == nil || n != 22*2+2 {
					t.Fatalf("unknown NOR ID allowed subsequent commands: %d %v", n, err)
				}
			} else if injected == 0 {
				if err != nil || len(data) != physicalFlashSize || n != 22*2+3+2*(physicalFlashSize/256) {
					t.Fatalf("read failed %d %v", n, err)
				}
			} else if err == nil || n != injected {
				t.Fatalf("continued after simulated failure %d: %d %v", injected, n, err)
			}
		}
	}
}

func TestNativeReadStockPayload(t *testing.T) {
	dumpPath := os.Getenv("VADER5_NATIVE_SI_3518")

	imagePath := os.Getenv("VADER5_SI_3518")
	if dumpPath == "" || imagePath == "" {
		t.Skip("local physical read and stock image fixtures not provided")
	}

	dump, err := os.ReadFile(dumpPath)
	if err != nil {
		t.Fatal(err)
	}

	img, err := firmware.Read(imagePath)
	if err != nil {
		t.Fatal(err)
	}

	want, err := firmware.SIPayload(img)
	if err != nil {
		t.Fatal(err)
	}

	if len(dump) != physicalFlashSize || len(want) != firmware.SIFlashSize {
		t.Fatal("unexpected physical dump geometry")
	}

	if !bytes.Equal(dump[:firmware.SIFlashSize], want) {
		count := 0

		for i := range want {
			if want[i] != dump[i] {
				count++
			}
		}

		t.Fatalf("factory payload differs from physical read in %d bytes", count)
	}

	t.Log("Native 3518 physical read matches reconstructed stock payload, including final marker; device-specific tail excluded.")
}
