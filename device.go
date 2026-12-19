package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

type attachment struct {
	kind                          target
	location, configPath, otaPath string
}

type identity struct {
	uid           [13]byte
	main, version uint16
	crc           uint32
}

type session struct {
	attachment
	config, ota port
	close       func()
}

func version(n uint16) string {
	return fmt.Sprintf("%x.%x.%x.%x", n>>12, (n>>8)&15, (n>>4)&15, n&15)
}

func bcd(a, b byte) (uint16, error) {
	if a>>4 > 9 || a&15 > 9 || b>>4 > 9 || b&15 > 9 {
		return 0, errors.New("invalid BCD firmware version")
	}

	return uint16(a)<<8 | uint16(b), nil
}

func sum(b []byte) (s byte) {
	for _, n := range b {
		s += n
	}

	return
}

// FFA0 uses unnumbered reports. Include the leading zero only on writes.
func configQuery(ctx context.Context, d port, cmd byte, payload ...byte) ([]byte, error) {
	req := [33]byte{0, 0x5a, 0xa5, cmd, byte(len(payload) + 2)}
	copy(req[5:], payload)
	req[32] = sum(req[3:32])

	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	if err := write(ctx, d, req[:]); err != nil {
		return nil, err
	}

	for {
		b, err := read(ctx, d)
		if err != nil {
			return nil, fmt.Errorf("command 0x%02x: %w", cmd, err)
		}

		if len(b) == 33 && b[0] == 0 {
			b = b[1:]
		}

		if len(b) < 3 || !bytes.Equal(b[:3], req[1:4]) {
			continue
		}

		if len(b) != 32 || b[3] != 1 || b[4] != 0 || b[31] != sum(b[2:31]) {
			return nil, fmt.Errorf("invalid response to command 0x%02x", cmd)
		}

		return b, nil
	}
}

func probe(ctx context.Context, s *session) (identity, error) {
	var id identity

	h, err := configQuery(ctx, s.config, 1)
	if err != nil {
		return id, err
	}

	if h[5] != 130 {
		return id, fmt.Errorf("expected Vader 5 Pro (130), got type %d", h[5])
	}

	i := 27

	switch s.kind {
	case rf:
		if h[6] != 0 {
			return id, errors.New("expected wired F5")
		}
	case dongle:
		if h[6] != 1 || h[12]>>4 != 4 {
			return id, errors.New("unexpected receiver mode or chip")
		}

		i = 17
	default:
		return id, errors.New("unknown OTA target")
	}

	id.main, err = bcd(h[15], h[16])
	if err != nil {
		return id, err
	}

	id.version, err = bcd(h[i], h[i+1])
	if err != nil {
		return id, err
	}

	u, err := configQuery(ctx, s.config, 4)
	if err != nil {
		return id, err
	}

	copy(id.uid[:], u[5:18])

	if le.Uint16(id.uid[:]) != 0x2014 || bytes.Equal(id.uid[2:], make([]byte, 11)) ||
		bytes.Equal(id.uid[2:], bytes.Repeat([]byte{255}, 11)) || !bytes.Equal(u[18:31], make([]byte, 13)) {
		return id, errors.New("invalid board identity")
	}

	id.crc, err = installedCRC(ctx, s.ota)

	return id, err
}

// VENDOR_INFO reads the CRC stored at the end of the active image.
// This does not request update mode or read back the complete flash.
func installedCRC(ctx context.Context, d port) (uint32, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	p := report{5, 1}
	if err := write(ctx, d, p[:]); err != nil {
		return 0, err
	}

	b, err := read(ctx, d)
	if err != nil {
		return 0, fmt.Errorf("vendor info: %w", err)
	}

	if len(b) != 64 || !bytes.Equal(b[:8], []byte{5, 1, 8, 0, 4, 3, 2, 1}) {
		return 0, errors.New("unexpected vendor info reply")
	}

	return le.Uint32(b[8:]), nil
}

// requestMode starts the update mode of the Main (0) or radio (1) processor.
func (s *session) requestMode(ctx context.Context, component byte) error {
	b, err := configQuery(ctx, s.config, 0x1f, component)
	if err != nil {
		return err
	}

	if !bytes.Equal(b[5:31], make([]byte, 26)) {
		return fmt.Errorf("rejected (status %d)", b[5])
	}

	return nil
}

// program updates a Telink chip. See updater.programMain for the Main one.
func (s *session) program(ctx context.Context, img *image, out io.Writer) error {
	if s.kind != img.target {
		return errors.New("target mismatch")
	}

	stream := reports(img.data)

	switch s.kind {
	case rf:
		if err := s.requestMode(ctx, 1); err != nil {
			return fmt.Errorf("RF mode: %w", err)
		}
	case dongle:
		// The receiver accepts the same OTA reports directly on FFEE.
	default:
		return errors.New("unsupported target")
	}

	return transfer(ctx, s.ota, stream, out)
}
