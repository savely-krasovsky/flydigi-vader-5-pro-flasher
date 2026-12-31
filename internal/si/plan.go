package si

import (
	"bytes"
	"errors"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

const sectorSize = 4096

// planStep is one erase, program or CRC check of the plan.
type planStep struct {
	op     uint16
	addr   uint32
	length uint16
	crc    uint16
	data   []byte
}

// BuildPlan lists the steps that write img, in the order of the factory update
// to 3.6.0.5: a temporary header at 0x1000, the erase of every sector, the
// data sectors, then sectors 0 and 1, and at the end the CRC of every sector.
func BuildPlan(img *firmware.Image) ([]planStep, error) {
	flash, err := firmware.SIPayload(img)
	if err != nil {
		return nil, err
	}

	return buildPlanBytes(flash)
}

// buildPlanBytes is BuildPlan for a payload.
func buildPlanBytes(flash []byte) ([]planStep, error) {
	if len(flash)%sectorSize != 0 || len(flash) < 3*sectorSize || len(flash) > firmware.SIFlashSize {
		return nil, errors.New("invalid or unprotected SI flash range")
	}

	var plan []planStep

	erasedCRC := firmware.UFWCRC(bytes.Repeat([]byte{0xff}, sectorSize))
	erase := func(addr uint32) {
		plan = append(plan, planStep{op: opErase, addr: addr})
		plan = append(plan, planStep{op: opCheckCRC, addr: addr, length: sectorSize, crc: erasedCRC})
	}
	write := func(addr uint32, data []byte) {
		plan = append(plan, planStep{op: opProgram, addr: addr, length: uint16(len(data)), crc: firmware.UFWCRC(data), data: data})
	}

	erase(0x1000)
	write(0x1000, flash[:64])
	plan = append(plan, planStep{op: opCheckCRC, addr: 0x1000, length: 64, crc: firmware.UFWCRC(flash[:64])})

	erase(0)

	for off := 2 * sectorSize; off < len(flash); off += sectorSize {
		erase(uint32(off))
	}

	for off := 2 * sectorSize; off < len(flash); off += sectorSize {
		write(uint32(off), flash[off:off+sectorSize])
	}

	for _, off := range []int{0, sectorSize} {
		erase(uint32(off))
		write(uint32(off), flash[off:off+sectorSize])
	}

	for off := 0; off < len(flash); off += sectorSize {
		plan = append(plan, planStep{
			op: opCheckCRC, addr: uint32(off), length: sectorSize,
			crc: firmware.UFWCRC(flash[off : off+sectorSize]),
		})
	}

	return plan, nil
}
