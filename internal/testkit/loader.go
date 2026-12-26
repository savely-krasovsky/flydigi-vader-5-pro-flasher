package testkit

import (
	"bytes"
	"encoding/binary"
	"errors"
	"time"
)

// The layout is repeated here on purpose, so that a wrong constant in the
// program does not change the fakes along with it.
const (
	kitChunk     = 60
	kitFlashBase = 0x08000000
	kitFlashEnd  = 0x08100000
	kitMainBase  = 0x08005000
	kitSpareBase = 0x08040000
)

// Loader follows the feature handlers of Main 7.2.2.8. They never report
// flash errors and leave the previous report ID in replies.
type Loader struct {
	Writes [][]byte
	Reads  []byte
	Slot   []byte
	Meta   []byte
	offset int
	last   byte
	Closed bool
	Resets int
	metaAt time.Time     // the record's page erase started
	Erase  time.Duration // its length, 100 ms if zero

	Corrupt  int   // offset of a byte that fails to program
	FailAt   int   // number of the failing SET report
	BadFlag  bool  // activation record is not stored
	ResetErr error // reset cuts off its own reply
}

func (f *Loader) SendFeatureReport(p []byte) error {
	f.Writes = append(f.Writes, bytes.Clone(p))
	if len(f.Writes) == f.FailAt {
		return errors.New("unplugged")
	}

	f.last = p[0]

	switch p[0] {
	case 1:
		f.offset = int(binary.LittleEndian.Uint32(p[1:]))
	case 4:
		f.Slot = bytes.Repeat([]byte{0xff}, int(binary.LittleEndian.Uint32(p[1:])))
	case 2:
		f.offset += copy(f.Slot[f.offset:], p[3:3+int(p[1])])
		if f.Corrupt > 0 && f.offset > f.Corrupt {
			f.Slot[f.Corrupt] = ^f.Slot[f.Corrupt]
			f.Corrupt = 0
		}
	case 3:
		f.Meta = bytes.Clone(p[1:])
		f.metaAt = time.Now()

		if f.BadFlag {
			f.Meta[5]++
		}
	case 5:
		f.Resets++
		return f.ResetErr
	}

	return nil
}

func (f *Loader) GetFeatureReport(p []byte) (int, error) {
	f.Reads = append(f.Reads, p[0])

	// A request during the page erase of the record is refused.
	if !f.metaAt.IsZero() && time.Since(f.metaAt) < max(f.Erase, 100*time.Millisecond) {
		return 0, errors.New("stalled")
	}

	switch p[0] {
	case 2:
		p[1], p[2] = kitChunk, 0
		// The last reply continues with whatever follows the image.
		n := copy(p[3:], f.Slot[f.offset:])
		copy(p[3+n:], bytes.Repeat([]byte{0xee}, kitChunk))
		f.offset += kitChunk
	case 3:
		copy(p[1:], f.Meta)
	}

	p[0] = f.last

	return len(p), nil
}

func (f *Loader) Close() error {
	f.Closed = true
	return nil
}

// Flash follows the read handlers of Main 7.2.2.8: a host-controlled
// position added to the spare slot address, with no bounds. A read outside
// the flash would fault on the device and fails here.
type Flash struct {
	Mem    []byte
	offset uint32
	last   byte
	Sets   [][]byte
	Reads  int
	Resets int
	Stuck  bool // the position does not advance
}

func NewFlash() *Flash {
	f := &Flash{Mem: make([]byte, kitFlashEnd-kitFlashBase)}
	for i := range f.Mem {
		f.Mem[i] = byte(i ^ i>>8 ^ i>>16)
	}

	binary.LittleEndian.PutUint32(f.Mem[kitMainBase-kitFlashBase:], 0x2000a930)
	binary.LittleEndian.PutUint32(f.Mem[kitMainBase-kitFlashBase+4:], kitMainBase+0x101)

	return f
}

func (f *Flash) SendFeatureReport(p []byte) error {
	f.Sets = append(f.Sets, bytes.Clone(p))
	f.last = p[0]

	if bytes.Equal(p, []byte{5, 0xa5, 0xa5, 0xa5, 0xa5}) {
		f.Resets++
		return nil
	}

	if p[0] != 1 {
		return errors.New("write report reached the loader")
	}

	f.offset = binary.LittleEndian.Uint32(p[1:])

	return nil
}

func (f *Flash) GetFeatureReport(p []byte) (int, error) {
	switch p[0] {
	case 1:
		binary.LittleEndian.PutUint32(p[1:], f.offset)
	case 2:
		addr := f.offset + kitSpareBase
		if addr < kitFlashBase || addr > kitFlashEnd-kitChunk {
			return 0, errors.New("fault")
		}

		f.Reads++
		p[1], p[2] = kitChunk, 0
		copy(p[3:], f.Mem[addr-kitFlashBase:])

		if !f.Stuck {
			f.offset += kitChunk
		}
	default:
		return 0, errors.New("unexpected report")
	}

	p[0] = f.last

	return len(p), nil
}

func (f *Flash) Close() error { return nil }
