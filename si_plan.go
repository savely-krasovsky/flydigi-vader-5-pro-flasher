package main

import (
	"bytes"
	"errors"
)

const siSectorSize = 4096

type siStep struct {
	op     uint16
	addr   uint32
	length uint16
	crc    uint16
	data   []byte
}

// Construct a purely offline plan, matching the successful factory 3605
// trace including the temporary header, individual erase checks, delayed
// header sectors and final readback CRC requests. No executor exists yet.
func buildSIPlan(img *image) ([]siStep, error) {
	flash, err := siFactoryPayload(img)
	if err != nil {
		return nil, err
	}

	return buildSIPlanBytes(flash)
}

// Used by the factory-only wrapper and synthetic test simulations.
func buildSIPlanBytes(flash []byte) ([]siStep, error) {
	if len(flash)%siSectorSize != 0 || len(flash) < 3*siSectorSize || len(flash) > siFlashSize {
		return nil, errors.New("invalid or unprotected SI flash range")
	}

	var plan []siStep

	erasedCRC := ufwCRC(bytes.Repeat([]byte{0xff}, siSectorSize))
	erase := func(addr uint32) {
		plan = append(plan, siStep{op: 0xfb01, addr: addr})
		plan = append(plan, siStep{op: 0xfc13, addr: addr, length: siSectorSize, crc: erasedCRC})
	}
	write := func(addr uint32, data []byte) {
		plan = append(plan, siStep{op: 0xfb04, addr: addr, length: uint16(len(data)), crc: ufwCRC(data), data: data})
	}

	erase(0x1000)
	write(0x1000, flash[:64])
	plan = append(plan, siStep{op: 0xfc13, addr: 0x1000, length: 64, crc: ufwCRC(flash[:64])})

	erase(0)

	for off := 2 * siSectorSize; off < len(flash); off += siSectorSize {
		erase(uint32(off))
	}

	for off := 2 * siSectorSize; off < len(flash); off += siSectorSize {
		write(uint32(off), flash[off:off+siSectorSize])
	}

	for _, off := range []int{0, siSectorSize} {
		erase(uint32(off))
		write(uint32(off), flash[off:off+siSectorSize])
	}

	for off := 0; off < len(flash); off += siSectorSize {
		plan = append(plan, siStep{
			op: 0xfc13, addr: uint32(off), length: siSectorSize,
			crc: ufwCRC(flash[off : off+siSectorSize]),
		})
	}

	return plan, nil
}
