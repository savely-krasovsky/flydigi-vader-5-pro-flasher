package testkit

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
)

// The layout is repeated here on purpose, as for the Main loader.
const (
	kitSILoaderBase = 0x12000
	kitSILoaderSize = 11264
	kitSICode       = 0x39000 // the area an update may erase and program
	kitSISector     = 4096
	kitSIPage       = 256
	kitSIBlock      = 512
	kitSIReply      = 16
)

// SICommand is one request as the SI loader receives it.
type SICommand struct {
	Op   uint16
	Addr uint32
	Out  bool
	N    int // its number, from 1
}

// SILoader follows the USB loader of the SI chip, a JieLi BR23, and the
// ROM commands that start it. A command the real update never sends fails
// the test.
type SILoader struct {
	t testing.TB

	Flash  []byte // physical contents
	RAM    []byte // the loader as the host uploaded it
	Blob   []byte // if set, the only loader that may be started
	ID     uint32 // NOR identity, 0xcd7013 if zero
	Jumped bool   // the loader runs
	Armed  bool   // the host allowed erasing and programming

	ReadOnly bool // RAM transfers, the jump and Enable fail the test too

	Calls  int // commands received
	Reads  int // flash reads among them
	Writes int // erases and programs carried out

	// Validate is the program's own check of a command. An error fails the test.
	Validate func(out bool, c [16]byte, data []byte) error
	// Before runs ahead of a command. With done the fake leaves the command
	// alone: the hook has answered it, or err tells the host that it failed.
	Before func(c SICommand, data []byte) (done bool, err error)
	// After runs once a command took effect. It may change the reply or
	// return an error, which loses the reply.
	After func(c SICommand, data []byte) error
}

// NewSILoader returns a loader over flash, which it changes in place.
func NewSILoader(t testing.TB, flash []byte) *SILoader {
	t.Helper()

	return &SILoader{t: t, Flash: flash, RAM: make([]byte, kitSILoaderSize)}
}

// Enable is the write guard that the program switches.
func (l *SILoader) Enable(on bool) {
	if l.ReadOnly {
		l.t.Fatal("SI fake: write guard touched during a read-only operation")
	}

	l.Armed = on
}

// Exchange carries out one command.
func (l *SILoader) Exchange(_ context.Context, out bool, c [16]byte, data []byte) error {
	l.Calls++

	cmd := SICommand{Op: binary.BigEndian.Uint16(c[:2]), Addr: binary.BigEndian.Uint32(c[2:6]), Out: out, N: l.Calls}
	if cmd.Op == 0xfd05 {
		l.Reads++
	}

	if l.Validate != nil {
		if err := l.Validate(out, c, data); err != nil {
			l.t.Fatalf("SI fake: command %#x at %#x refused by the program's check: %v", cmd.Op, cmd.Addr, err)
		}
	}

	l.check(cmd, data)

	if l.Before != nil {
		if done, err := l.Before(cmd, data); done || err != nil {
			return err
		}
	}

	l.perform(cmd, data)

	if l.After != nil {
		return l.After(cmd, data)
	}

	return nil
}

func (l *SILoader) check(c SICommand, data []byte) {
	addr, n := uint64(c.Addr), uint64(len(data))
	ok := false

	switch c.Op {
	case 0xfb06, 0xfd07:
		ok = !l.ReadOnly && !l.Jumped && c.Out == (c.Op == 0xfb06) && n == kitSIBlock &&
			addr >= kitSILoaderBase && addr+n <= kitSILoaderBase+kitSILoaderSize
	case 0xfb08:
		ok = !l.ReadOnly && !l.Jumped && !c.Out && n == kitSIReply && addr == kitSILoaderBase &&
			(l.Blob == nil || bytes.Equal(l.RAM, l.Blob))
	case 0xfc0a, 0xfc14:
		ok = !c.Out && n == kitSIReply
	case 0xfd05:
		ok = !c.Out && n == kitSIPage && addr+n <= uint64(len(l.Flash)) && l.started()
	case 0xfb01:
		ok = l.Armed && !c.Out && n == kitSIReply && addr%kitSISector == 0 && addr+kitSISector <= kitSICode && l.started()
	case 0xfb04:
		ok = l.Armed && c.Out && addr+n <= kitSICode && l.started()
	}

	if !ok {
		l.t.Fatalf("SI fake: unexpected command %#x at %#x, out=%t, %d bytes, jumped=%t, armed=%t",
			c.Op, c.Addr, c.Out, len(data), l.Jumped, l.Armed)
	}
}

// started tells whether flash commands can be served. Without Blob the test
// attaches to a loader that already runs.
func (l *SILoader) started() bool {
	return l.Blob == nil || l.Jumped
}

func (l *SILoader) perform(c SICommand, data []byte) {
	switch c.Op {
	case 0xfb06:
		copy(l.RAM[c.Addr-kitSILoaderBase:], data)
	case 0xfd07:
		copy(data, l.RAM[c.Addr-kitSILoaderBase:])
	case 0xfb08:
		l.Jumped = true
		data[0], data[1] = 0xfb, 0x08
	case 0xfc0a:
		id := l.ID
		if id == 0 {
			id = 0xcd7013
		}

		data[0], data[1], data[2] = 0xfc, 0x0a, 3
		binary.LittleEndian.PutUint32(data[4:8], id)
	case 0xfc14:
		data[0], data[1] = 0xfc, 0x14
		binary.BigEndian.PutUint32(data[2:6], kitSIPage)
	case 0xfd05:
		copy(data, l.Flash[c.Addr:])
	case 0xfb01:
		l.Writes++

		for i := range kitSISector {
			l.Flash[int(c.Addr)+i] = 0xff
		}

		data[0], data[1] = 0xfb, 0x01
	case 0xfb04:
		l.Writes++

		// NOR flash only clears bits.
		for i, v := range data {
			if l.Flash[int(c.Addr)+i]&v != v {
				l.t.Fatalf("SI fake: program at %#x sets a bit without an erase", int(c.Addr)+i)
			}

			l.Flash[int(c.Addr)+i] &= v
		}
	}
}

// SIApplication returns n bytes that start like an application for the SI
// chip and are no factory one.
func SIApplication(n int) []byte {
	app := bytes.Repeat([]byte{0x13, 0x37, 0xc0, 0xde}, n/4+1)[:n]
	copy(app, []byte{0x81, 0xea})
	copy(app[16:], []byte{0xd8, 0xe8, 0x07, 0x00, 0xc0, 0xff})
	copy(app[24:], []byte{0xe3, 0x01, 0xc1, 0xff, 0x00, 0x00, 0x80, 0x00, 0xc2, 0xff, 0x00, 0x00, 0x00, 0x00, 0xa2, 0xa2})

	return app
}
