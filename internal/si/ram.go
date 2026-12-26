package si

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

const (
	ramProbeSize         = 512
	loaderAddress uint32 = 0x12000
)

// The public JL UBOOT ROM protocol pads the CDB with 0xff. A single fixed
// volatile address in BR23 RAM is checked; the command never jumps or
// touches persistent flash, chip keys, or device-specific metadata.
func ramProbeCDB(out bool, data []byte) ([16]byte, error) {
	var c [16]byte
	if len(data) != ramProbeSize {
		return c, errors.New("invalid SI RAM probe block size")
	}

	for i := range c {
		c[i] = 0xff
	}

	c[0], c[1] = 0xfd, 0x07
	binary.BigEndian.PutUint32(c[2:6], loaderAddress)
	binary.BigEndian.PutUint16(c[6:8], ramProbeSize)

	if out {
		c[0], c[1], c[8] = 0xfb, 0x06, 0
		le.PutUint16(c[9:11], firmware.UFWCRC(data))
	}

	return c, nil
}

func verifyRAM(ctx context.Context, exchange func(context.Context, bool, [16]byte, []byte) error) error {
	if exchange == nil {
		return errors.New("missing SI RAM transport")
	}

	transfer := func(out bool, buf []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		c, err := ramProbeCDB(out, buf)
		if err != nil {
			return err
		}

		return exchange(ctx, out, c, buf)
	}

	first, second := make([]byte, ramProbeSize), make([]byte, ramProbeSize)
	if err := transfer(false, first); err != nil {
		return fmt.Errorf("initial RAM read: %w", err)
	}

	if err := transfer(false, second); err != nil {
		return fmt.Errorf("second RAM read: %w", err)
	}

	if !bytes.Equal(first, second) {
		return errors.New("SI RAM reads differ; no write attempted")
	}

	challenge := make([]byte, ramProbeSize)
	if _, err := rand.Read(challenge); err != nil {
		return err
	}

	if bytes.Equal(challenge, first) {
		return errors.New("RAM challenge matches original unexpectedly")
	}

	if err := transfer(true, challenge); err != nil {
		return fmt.Errorf("volatile RAM challenge write failed; stop and restart controller: %w", err)
	}

	if err := transfer(false, second); err != nil {
		return fmt.Errorf("volatile RAM challenge read failed; stop and restart controller: %w", err)
	}

	if !bytes.Equal(challenge, second) {
		return errors.New("SI RAM challenge mismatch; no further writes; restart controller")
	}

	if err := transfer(true, first); err != nil {
		return fmt.Errorf("volatile RAM restore failed; restart controller: %w", err)
	}

	if err := transfer(false, second); err != nil {
		return fmt.Errorf("volatile RAM restore verification failed; restart controller: %w", err)
	}

	if !bytes.Equal(first, second) {
		return errors.New("SI RAM restore mismatch; restart controller")
	}

	return nil
}
