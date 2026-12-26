package main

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

// fakeLoader follows the feature handlers of Main 7.2.2.8. They never report
// flash errors and leave the previous report ID in replies.
type fakeLoader struct {
	writes [][]byte
	reads  []byte
	slot   []byte
	meta   []byte
	offset int
	last   byte
	closed bool
	resets int
	metaAt time.Time     // the record's page erase started
	erase  time.Duration // its length, 100 ms if zero

	corrupt  int   // offset of a byte that fails to program
	failAt   int   // number of the failing SET report
	badFlag  bool  // activation record is not stored
	resetErr error // reset cuts off its own reply
}

func (f *fakeLoader) SendFeatureReport(p []byte) error {
	f.writes = append(f.writes, bytes.Clone(p))
	if len(f.writes) == f.failAt {
		return errors.New("unplugged")
	}

	f.last = p[0]

	switch p[0] {
	case 1:
		f.offset = int(binary.LittleEndian.Uint32(p[1:]))
	case 4:
		f.slot = bytes.Repeat([]byte{0xff}, int(binary.LittleEndian.Uint32(p[1:])))
	case 2:
		f.offset += copy(f.slot[f.offset:], p[3:3+int(p[1])])
		if f.corrupt > 0 && f.offset > f.corrupt {
			f.slot[f.corrupt] = ^f.slot[f.corrupt]
			f.corrupt = 0
		}
	case 3:
		f.meta = bytes.Clone(p[1:])
		f.metaAt = time.Now()

		if f.badFlag {
			f.meta[5]++
		}
	case 5:
		f.resets++
		return f.resetErr
	}

	return nil
}

func (f *fakeLoader) GetFeatureReport(p []byte) (int, error) {
	f.reads = append(f.reads, p[0])

	// A request during the page erase of the record is refused.
	if !f.metaAt.IsZero() && time.Since(f.metaAt) < max(f.erase, 100*time.Millisecond) {
		return 0, errors.New("stalled")
	}

	switch p[0] {
	case 2:
		p[1], p[2] = kitChunk, 0
		// The last reply continues with whatever follows the image.
		n := copy(p[3:], f.slot[f.offset:])
		copy(p[3+n:], bytes.Repeat([]byte{0xee}, kitChunk))
		f.offset += kitChunk
	case 3:
		copy(p[1:], f.meta)
	}

	p[0] = f.last

	return len(p), nil
}

func (f *fakeLoader) Close() error {
	f.closed = true
	return nil
}

// fakeFlash follows the read handlers of Main 7.2.2.8: a host-controlled
// position added to the spare slot address, with no bounds. A read outside
// the flash would fault on the device and fails here.
type fakeFlash struct {
	mem    []byte
	offset uint32
	last   byte
	sets   [][]byte
	reads  int
	resets int
	stuck  bool // the position does not advance
}

func newFlash() *fakeFlash {
	f := &fakeFlash{mem: make([]byte, kitFlashEnd-kitFlashBase)}
	for i := range f.mem {
		f.mem[i] = byte(i ^ i>>8 ^ i>>16)
	}

	binary.LittleEndian.PutUint32(f.mem[kitMainBase-kitFlashBase:], 0x2000a930)
	binary.LittleEndian.PutUint32(f.mem[kitMainBase-kitFlashBase+4:], kitMainBase+0x101)

	return f
}

func (f *fakeFlash) SendFeatureReport(p []byte) error {
	f.sets = append(f.sets, bytes.Clone(p))
	f.last = p[0]

	if bytes.Equal(p, []byte{5, 0xa5, 0xa5, 0xa5, 0xa5}) {
		f.resets++
		return nil
	}

	if p[0] != 1 {
		return errors.New("write report reached the loader")
	}

	f.offset = binary.LittleEndian.Uint32(p[1:])

	return nil
}

func (f *fakeFlash) GetFeatureReport(p []byte) (int, error) {
	switch p[0] {
	case 1:
		binary.LittleEndian.PutUint32(p[1:], f.offset)
	case 2:
		addr := f.offset + kitSpareBase
		if addr < kitFlashBase || addr > kitFlashEnd-kitChunk {
			return 0, errors.New("fault")
		}

		f.reads++
		p[1], p[2] = kitChunk, 0
		copy(p[3:], f.mem[addr-kitFlashBase:])

		if !f.stuck {
			f.offset += kitChunk
		}
	default:
		return 0, errors.New("unexpected report")
	}

	p[0] = f.last

	return len(p), nil
}

func (f *fakeFlash) Close() error { return nil }
