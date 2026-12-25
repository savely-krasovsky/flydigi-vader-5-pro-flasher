package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

const siOpenLoaderHash = "7384429e33ee1f340fbffe46aa928a0099c163e1374a40f6f9f27468a6f16ddf"
const siOpenLoaderSize = 11264
const siPhysicalFlashSize = 524288

// Public jl-uboot-tool protocol and user-supplied BR23 loader blob.
// No DLL execution or extraction, and no loader binary redistributed.
// Host side uses only the explicitly tagged, independently verified commands.
type siReadOnlyExchange func(context.Context, bool, [16]byte, []byte) error

func siOpenCDB(op uint16, address uint32, size uint16, data []byte) [16]byte {
	var c [16]byte
	for i := range c {
		c[i] = 0xff
	}

	binary.BigEndian.PutUint16(c[:2], op)

	switch op {
	case 0xfb06, 0xfd07, 0xfd05, 0xfb08, 0xfb04:
		binary.BigEndian.PutUint32(c[2:6], address)
		binary.BigEndian.PutUint16(c[6:8], size)

		if op == 0xfb06 || op == 0xfb04 {
			c[8] = 0
			le.PutUint16(c[9:11], ufwCRC(data))
		}
	case 0xfb01, 0xfc0c:
		binary.BigEndian.PutUint32(c[2:6], address)
	}

	return c
}

func verifyOpenLoader(blob []byte) error {
	if len(blob) != siOpenLoaderSize || fmt.Sprintf("%x", sha256.Sum256(blob)) != siOpenLoaderHash {
		return errors.New("unverified local BR23 loader blob")
	}

	return nil
}

// Upload only a pinned, publicly distributed RAM loader, verify each packet,
// and expose read-only flash operations. Never issues erase/program/key writes.
func prepareSIOpenLoader(ctx context.Context, loader []byte, xfer siReadOnlyExchange) error {
	if err := verifyOpenLoader(loader); err != nil {
		return err
	}

	if xfer == nil {
		return errors.New("missing SI transport")
	}

	for i := 0; i < len(loader); i += 512 {
		a := siROMAddress + uint32(i)

		b := bytes.Clone(loader[i : i+512])
		if err := xfer(ctx, true, siOpenCDB(0xfb06, a, 512, b), b); err != nil {
			return fmt.Errorf("RAM loader write at %#x: %w", a, err)
		}

		back := make([]byte, 512)
		if err := xfer(ctx, false, siOpenCDB(0xfd07, a, 512, nil), back); err != nil {
			return fmt.Errorf("RAM loader readback at %#x: %w", a, err)
		}

		if !bytes.Equal(b, back) {
			return fmt.Errorf("RAM loader readback mismatch at %#x; no jump", a)
		}
	}

	reply := make([]byte, 16)
	if err := xfer(ctx, false, siOpenCDB(0xfb08, siROMAddress, 1, nil), reply); err != nil {
		return fmt.Errorf("RAM loader jump: %w", err)
	}

	if !bytes.Equal(reply[:2], []byte{0xfb, 0x08}) {
		return errors.New("unexpected RAM loader jump response")
	}

	if err := xfer(ctx, false, siOpenCDB(0xfc0a, 0, 0, nil), reply); err != nil {
		return err
	}

	if !bytes.Equal(reply[:2], []byte{0xfc, 0x0a}) || reply[2] != 3 || le.Uint32(reply[4:8]) != 0xcd7113 {
		return errors.New("unexpected target flash type or ID; read refused")
	}

	if err := xfer(ctx, false, siOpenCDB(0xfc14, 0, 0, nil), reply); err != nil {
		return err
	}

	if !bytes.Equal(reply[:2], []byte{0xfc, 0x14}) || binary.BigEndian.Uint32(reply[2:6]) < 256 {
		return errors.New("unexpected target USB buffer size")
	}

	fmt.Println("Verified public BR23 RAM loader readback, NOR identity and buffer.")

	return nil
}

func readSIOpenFlash(ctx context.Context, xfer siReadOnlyExchange) ([]byte, error) {
	read := func() ([]byte, error) {
		data := make([]byte, siPhysicalFlashSize)
		for i := 0; i < len(data); i += 256 {
			if err := xfer(ctx, false, siOpenCDB(0xfd05, uint32(i), 256, nil), data[i:i+256]); err != nil {
				return nil, fmt.Errorf("read flash at %#x: %w", i, err)
			}
		}

		return data, nil
	}

	first, err := read()
	if err != nil {
		return nil, err
	}

	second, err := read()
	if err != nil {
		return nil, err
	}

	if !bytes.Equal(first, second) {
		return nil, errors.New("two full SI reads differ")
	}

	fmt.Printf("Two %d-byte SI reads match, SHA-256 %x.\n", len(first), sha256.Sum256(first))

	return first, nil
}

func readSIPhysicalFlash(ctx context.Context, loader []byte, xfer siReadOnlyExchange) ([]byte, error) {
	if err := prepareSIOpenLoader(ctx, loader, xfer); err != nil {
		return nil, err
	}

	return readSIOpenFlash(ctx, xfer)
}

func saveSIRead(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	if _, err := f.Write(data); err != nil {
		return err
	}

	return f.Sync()
}
