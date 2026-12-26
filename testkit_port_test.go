package main

import (
	"bytes"
	"context"
)

type fakePort struct {
	replies, writes [][]byte
	short           bool
}

func (f *fakePort) Write(_ context.Context, b []byte) (int, error) {
	f.writes = append(f.writes, bytes.Clone(b))
	if f.short {
		return len(b) - 1, nil
	}

	return len(b), nil
}

func (f *fakePort) Read(_ context.Context, b []byte) (int, error) {
	if len(f.replies) == 0 {
		return 0, context.DeadlineExceeded
	}

	r := f.replies[0]
	f.replies = f.replies[1:]

	return copy(b, r), nil
}

func result(code byte) []byte {
	// Real firmware leaves unspecified bytes after the status.
	b := bytes.Repeat([]byte{0xcc}, 64)
	copy(b, []byte{5, 2, 3, 0, 6, 0xff, code})

	return b
}

func echo[R ~[64]byte](stream []R, endEcho bool) *fakePort {
	f := new(fakePort)

	for i := range stream {
		if i < len(stream)-1 || endEcho {
			f.replies = append(f.replies, stream[i][:])
		}
	}

	f.replies = append(f.replies, result(0))

	return f
}

// checksum closes a configuration frame.
func checksum(b []byte) (s byte) {
	for _, v := range b {
		s += v
	}

	return s
}

func reply(cmd byte, data ...byte) []byte {
	var p [32]byte
	copy(p[:], []byte{0x5a, 0xa5, cmd, 1, 0})
	copy(p[5:], data)
	p[31] = checksum(p[2:31])

	return p[:]
}

func configRequest(cmd, size, component, check byte) []byte {
	var p [33]byte
	copy(p[:], []byte{0, 0x5a, 0xa5, cmd, size, component})
	p[32] = check

	return p[:]
}

// Factory Main 7.1.5.4 leaves the 0x1f request in the reply buffer; the
// dispatcher only recomputes the trailing checksum.
func legacyModeEcho(component byte) []byte {
	var p [32]byte
	copy(p[:], []byte{0x5a, 0xa5, 0x1f, 3, component})
	p[31] = checksum(p[2:31])

	return p[:]
}

// probePorts answers one probe of a controller (rf) or a receiver (dongle).
func probePorts(kind string, main, version uint16, mode byte) (cfg, ota *fakePort) {
	h := reply(1, 130)
	h[6] = mode

	if kind == "dongle" {
		h[12] = 0x40
	}

	copy(h[15:], []byte{byte(main >> 8), byte(main)})

	at := 27
	if kind == "dongle" {
		at = 17
	}

	copy(h[at:], []byte{byte(version >> 8), byte(version)})
	h[19], h[20] = 0x36, 0x05
	h[31] = checksum(h[2:31])
	cfg = &fakePort{replies: [][]byte{
		{0xef, 0, 0}, // ignore concurrent gamepad input
		append([]byte{0}, h...),
		reply(4, 0x14, 0x20, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11),
	}}
	info := [64]byte{5, 1, 8, 0, 4, 3, 2, 1, 0xdc, 0xda, 0x98, 0x9f}
	ota = &fakePort{replies: [][]byte{info[:]}}

	return cfg, ota
}
