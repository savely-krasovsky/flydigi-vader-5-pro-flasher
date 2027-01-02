package device

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

// Includes the nonzero HID report ID in byte zero.
type report [64]byte

func blockCRC(p []byte) uint16 {
	crc := uint16(0xffff)
	for _, b := range p {
		crc ^= uint16(b)
		for range 8 {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0xa001
			} else {
				crc >>= 1
			}
		}
	}

	return crc
}

// Reports splits an image into the OTA reports of a Telink chip.
func Reports(b []byte) []report {
	n := (len(b) + 15) / 16
	out := make([]report, 0, 2+(n+2)/3)
	out = append(out, report{5, 2, 2, 0, 1, 0xff})

	for first := 0; first < n; first += 3 {
		count := min(3, n-first)

		p := report{5, 2, byte(20 * count)}
		for j := range count {
			i := first + j
			rec := p[4+20*j : 4+20*(j+1)]
			le.PutUint16(rec, uint16(i))

			for k := 2; k < 18; k++ {
				rec[k] = 0xff
			}

			copy(rec[2:18], b[i*16:min(len(b), (i+1)*16)])
			le.PutUint16(rec[18:], blockCRC(rec[:18]))
		}

		out = append(out, p)
	}

	end := report{5, 2, 6, 0, 2, 0xff}
	last := uint16(n - 1)
	le.PutUint16(end[6:], last)
	le.PutUint16(end[8:], -last)

	return append(out, end)
}

type port interface {
	Read(context.Context, []byte) (int, error)
	Write(context.Context, []byte) (int, error)
}

// Write sends one complete report.
func Write(ctx context.Context, d port, b []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	n, err := d.Write(ctx, b)
	if err != nil {
		return err
	}

	if n != len(b) {
		return io.ErrShortWrite
	}

	return nil
}

func read(ctx context.Context, d port) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var p [65]byte

	n, err := d.Read(ctx, p[:])
	if err != nil {
		return nil, err
	}

	if n <= 0 || n > 64 {
		return nil, fmt.Errorf("unexpected HID report size %d", n)
	}

	return p[:n], nil
}

var statusText = map[byte]string{
	1: "block index", 3: "block CRC", 4: "header readback", 7: "image CRC",
	9: "record length", 10: "boot marker", 11: "image size", 13: "device timeout",
}

// Each nonterminal report requires an exact echo. Never resend a write when
// the device may already have accepted it. END may be echoed before status.
func exchange(ctx context.Context, d port, p report, end bool) error {
	tx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err := Write(tx, d, p[:])

	cancel()

	if err != nil {
		return err
	}

	timeout := 5 * time.Second
	if end {
		timeout = 20 * time.Second
	}

	rx, stop := context.WithTimeout(ctx, timeout)
	defer stop()

	b, err := read(rx, d)
	if err != nil {
		return err
	}

	if bytes.Equal(b, p[:]) {
		if !end {
			return nil
		}

		b, err = read(rx, d)
		if err != nil {
			return err
		}
	}
	// The device initializes only the first seven bytes of a result.
	if len(b) < 7 || !bytes.Equal(b[:6], []byte{5, 2, 3, 0, 6, 0xff}) {
		return errors.New("unexpected OTA acknowledgment")
	}

	if b[6] != 0 {
		why := statusText[b[6]]
		if why == "" {
			why = "unknown error"
		}

		return fmt.Errorf("device rejected update (%s, status 0x%02x)", why, b[6])
	}

	if !end {
		return errors.New("premature success before END")
	}

	return nil
}

func transfer(ctx context.Context, d port, stream []report, log io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	progress := out.NewProgress(log, "Writing")

	for i, p := range stream {
		end := i == len(stream)-1
		if err := exchange(ctx, d, p, end); err != nil {
			phase := fmt.Sprintf("DATA %d", i)
			if i == 0 {
				phase = "START"
			} else if end {
				phase = "END"
			}

			return fmt.Errorf("%s: %w", phase, err)
		}

		if !end {
			progress.Set(i, len(stream)-2)
		}
	}

	return nil
}
