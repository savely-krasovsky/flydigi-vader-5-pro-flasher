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

// ramProbeCDB builds the command that reads or writes the probe block at
// loaderAddress. The probe touches RAM only.
func ramProbeCDB(out bool, data []byte) ([16]byte, error) {
	var cdb [16]byte
	if len(data) != ramProbeSize {
		return cdb, errors.New("invalid SI RAM probe block size")
	}

	for i := range cdb {
		cdb[i] = 0xff
	}

	cdb[0], cdb[1] = 0xfd, 0x07
	binary.BigEndian.PutUint32(cdb[2:6], loaderAddress)
	binary.BigEndian.PutUint16(cdb[6:8], ramProbeSize)

	if out {
		cdb[0], cdb[1], cdb[8] = 0xfb, 0x06, 0
		le.PutUint16(cdb[9:11], firmware.UFWCRC(data))
	}

	return cdb, nil
}

// verifyRAM writes random bytes to the probe block, reads them back and
// restores what was there.
func verifyRAM(ctx context.Context, xfer exchange) error {
	if xfer == nil {
		return errors.New("missing SI RAM transport")
	}

	transfer := func(out bool, block []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		cdb, err := ramProbeCDB(out, block)
		if err != nil {
			return err
		}

		return xfer(ctx, out, cdb, block)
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
