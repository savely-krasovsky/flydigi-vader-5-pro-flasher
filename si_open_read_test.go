package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"testing"
)

func TestOpenReadUnverifiedLoaderNeverTouchesTransport(t *testing.T) {
	_, err := readSIPhysicalFlash(context.Background(), make([]byte, siOpenLoaderSize), func(context.Context, bool, [16]byte, []byte) error {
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

	for _, injected := range []int{0, 1, 2, 45, 50, 2100} {
		n := 0
		phase := 0

		data, err := readSIPhysicalFlash(context.Background(), blob, func(_ context.Context, out bool, c [16]byte, b []byte) error {
			n++
			if n == injected {
				return errors.New("injected failure")
			}

			op := binary.BigEndian.Uint16(c[:2])
			a := binary.BigEndian.Uint32(c[2:6])

			switch op {
			case 0xfb06, 0xfd07:
				if phase != 0 || a < siROMAddress || a+512 > siROMAddress+uint32(len(blob)) || len(b) != 512 {
					t.Fatal("invalid loader RAM command")
				}

				offset := a - siROMAddress
				if out {
					copy(mem[offset:offset+512], b)
				} else {
					copy(b, mem[offset:offset+512])
				}
			case 0xfb08:
				if phase != 0 || !bytes.Equal(mem, blob) || out || a != siROMAddress {
					t.Fatal("unverified jump")
				}

				phase = 1
				b[0], b[1] = 0xfb, 0x08
			case 0xfc0a:
				b[0], b[1], b[2] = 0xfc, 0x0a, 3
				le.PutUint32(b[4:8], 0xcd7113)
			case 0xfc14:
				b[0], b[1] = 0xfc, 0x14
				binary.BigEndian.PutUint32(b[2:6], 256)
			case 0xfd05:
				if phase != 1 || out || a+256 > siPhysicalFlashSize || len(b) != 256 {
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
		if injected == 0 {
			if err != nil || len(data) != siPhysicalFlashSize || n != 22*2+3+2*(siPhysicalFlashSize/256) {
				t.Fatalf("read failed %d %v", n, err)
			}
		} else if err == nil || n != injected {
			t.Fatalf("continued after simulated failure %d: %d %v", injected, n, err)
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

	img, err := readImage(imagePath)
	if err != nil {
		t.Fatal(err)
	}

	want, err := siFactoryPayload(img)
	if err != nil {
		t.Fatal(err)
	}

	if len(dump) != siPhysicalFlashSize || len(want) != siFlashSize {
		t.Fatal("unexpected physical dump geometry")
	}

	if !bytes.Equal(dump[:siFlashSize], want) {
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
