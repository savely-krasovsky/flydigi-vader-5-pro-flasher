package si

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

var le = binary.LittleEndian

// The loader is br23loader.bin of jl-uboot-tool, supplied by the user. Builds
// do not contain it: the copy in internal/testkit/testdata is only read by
// the tests.
const (
	loaderSHA256      = "7384429e33ee1f340fbffe46aa928a0099c163e1374a40f6f9f27468a6f16ddf"
	loaderSize        = 11264
	physicalFlashSize = 524288
)

// Commands of the BR23 ROM and of the loader it starts, as in jl-uboot-tool.
const (
	opErase       = 0xfb01 // erase one flash sector
	opProgram     = 0xfb04 // program flash
	opRAMWrite    = 0xfb06
	opJump        = 0xfb08 // start the code in RAM
	opNORIdentity = 0xfc0a
	opRunApp      = 0xfc0c // leave the loader and start the firmware
	opCheckCRC    = 0xfc13 // a plan step only: compare the CRC of a range
	opBufferSize  = 0xfc14
	opFlashRead   = 0xfd05
	opRAMRead     = 0xfd07
)

// exchange sends one command block to the chip and moves its data. out is
// true when the data goes to the chip.
type exchange func(ctx context.Context, out bool, cdb [16]byte, data []byte) error

// loaderCDB builds a command block. The bytes a command does not use are 0xff.
func loaderCDB(op uint16, address uint32, size uint16, data []byte) [16]byte {
	var cdb [16]byte
	for i := range cdb {
		cdb[i] = 0xff
	}

	binary.BigEndian.PutUint16(cdb[:2], op)

	switch op {
	case opRAMWrite, opRAMRead, opFlashRead, opJump, opProgram:
		binary.BigEndian.PutUint32(cdb[2:6], address)
		binary.BigEndian.PutUint16(cdb[6:8], size)

		if op == opRAMWrite || op == opProgram {
			cdb[8] = 0
			le.PutUint16(cdb[9:11], firmware.UFWCRC(data))
		}
	case opErase, opRunApp:
		binary.BigEndian.PutUint32(cdb[2:6], address)
	}

	return cdb
}

// verifyOpenLoader accepts only the pinned loader.
func verifyOpenLoader(blob []byte) error {
	if len(blob) != loaderSize || fmt.Sprintf("%x", sha256.Sum256(blob)) != loaderSHA256 {
		return errors.New("unverified local BR23 loader blob")
	}

	return nil
}

// validateNORIdentity accepts only the flash chips listed in norIDs.
func validateNORIdentity(reply []byte) error {
	if len(reply) != 16 {
		return fmt.Errorf("unexpected target NOR identity response length %d (want 16)", len(reply))
	}

	id := le.Uint32(reply[4:8])
	if !bytes.Equal(reply[:2], []byte{0xfc, 0x0a}) || reply[2] != 3 || !slices.Contains(norIDs, id) {
		return fmt.Errorf("unexpected target flash type or ID: opcode %x, type %d, ID %#08x (raw %x)", reply[:2], reply[2], id, reply[4:8])
	}

	return nil
}

// prepareLoader uploads the pinned loader into RAM, reads every block back,
// starts it and checks the flash chip. It does not write to flash.
func prepareLoader(ctx context.Context, loader []byte, xfer exchange) error {
	if err := verifyOpenLoader(loader); err != nil {
		return err
	}

	if xfer == nil {
		return errors.New("missing SI transport")
	}

	for i := 0; i < len(loader); i += 512 {
		addr := loaderAddress + uint32(i)

		block := bytes.Clone(loader[i : i+512])
		if err := xfer(ctx, true, loaderCDB(opRAMWrite, addr, 512, block), block); err != nil {
			return fmt.Errorf("RAM loader write at %#x: %w", addr, err)
		}

		back := make([]byte, 512)
		if err := xfer(ctx, false, loaderCDB(opRAMRead, addr, 512, nil), back); err != nil {
			return fmt.Errorf("RAM loader readback at %#x: %w", addr, err)
		}

		if !bytes.Equal(block, back) {
			return fmt.Errorf("RAM loader readback mismatch at %#x; no jump", addr)
		}
	}

	reply := make([]byte, 16)
	if err := xfer(ctx, false, loaderCDB(opJump, loaderAddress, 1, nil), reply); err != nil {
		return fmt.Errorf("RAM loader jump: %w", err)
	}

	if !bytes.Equal(reply[:2], []byte{0xfb, 0x08}) {
		return errors.New("unexpected RAM loader jump response")
	}

	if err := verifyRunningLoader(ctx, xfer); err != nil {
		return err
	}

	fmt.Fprintln(messages, "Verified public BR23 RAM loader readback, NOR identity and buffer.")

	return nil
}

// loaderIdentity is what the running loader reports about itself.
type loaderIdentity struct{ norID, bufferSize uint32 }

// queryLoader asks the running loader for the flash chip and its buffer size.
func queryLoader(ctx context.Context, xfer exchange) (loaderIdentity, error) {
	var id loaderIdentity

	reply := make([]byte, 16)
	if err := xfer(ctx, false, loaderCDB(opNORIdentity, 0, 0, nil), reply); err != nil {
		return id, err
	}

	if err := validateNORIdentity(reply); err != nil {
		return id, fmt.Errorf("%w; read refused", err)
	}

	id.norID = le.Uint32(reply[4:8])
	clear(reply)

	if err := xfer(ctx, false, loaderCDB(opBufferSize, 0, 0, nil), reply); err != nil {
		return id, err
	}

	if !bytes.Equal(reply[:2], []byte{0xfc, 0x14}) || binary.BigEndian.Uint32(reply[2:6]) < 256 {
		return id, errors.New("unexpected target USB buffer size")
	}

	id.bufferSize = binary.BigEndian.Uint32(reply[2:6])

	return id, nil
}

// verifyRunningLoader checks the flash chip and buffer size of the loader.
func verifyRunningLoader(ctx context.Context, xfer exchange) error {
	_, err := queryLoader(ctx, xfer)
	return err
}

// readPrewriteCanary is readPrewriteBound without a known loader identity.
func readPrewriteCanary(ctx context.Context, xfer exchange, check func() error) ([]byte, error) {
	var identity loaderIdentity
	return readPrewriteBound(ctx, xfer, check, &identity, retryablePrewriteRead)
}

// verifyLoaderBinding checks that the chip is still attached and that the
// running loader reports the flash chip and buffer size it reported first. An
// empty identity is filled by the first call.
func verifyLoaderBinding(ctx context.Context, xfer exchange, check func() error, identity *loaderIdentity) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := check(); err != nil {
		return err
	}

	now, err := queryLoader(ctx, xfer)
	if err != nil {
		return err
	}

	if *identity == (loaderIdentity{}) {
		*identity = now
	} else if now != *identity {
		return errors.New("running loader NOR identity or buffer changed")
	}

	return check()
}

// readPrewriteBound reads the whole flash with readFlashCanary and checks the
// running loader before and after.
func readPrewriteBound(
	ctx context.Context,
	xfer exchange,
	check func() error,
	identity *loaderIdentity,
	retryable func(error) bool,
) ([]byte, error) {
	verify := func() error { return verifyLoaderBinding(ctx, xfer, check, identity) }
	if err := verify(); err != nil {
		return nil, err
	}

	data, err := readOnlyRetry(ctx, func() ([]byte, error) { return readFlashCanary(ctx, xfer) }, retryable, verify)
	if err != nil {
		return nil, err
	}

	if err = verify(); err != nil {
		return nil, err
	}

	return data, nil
}

// confirmBackupStillExact reads the whole flash once more after the
// confirmation and compares it with the backup. See compareFlash.
func confirmBackupStillExact(
	ctx context.Context,
	xfer exchange,
	check func() error,
	identity *loaderIdentity,
	before []byte,
	retryable func(error) bool,
) error {
	return compareFlash(ctx, xfer, check, identity, before, retryable, preEraseComparison)
}

// comparison holds the messages of one full flash comparison.
type comparison struct{ stage, mismatch, progress string }

var (
	preEraseComparison = comparison{
		stage:    "post-confirmation SI read",
		mismatch: "SI physical bytes differ from verified backup after confirmation",
		progress: "SI pre-erase exact source check",
	}
	postWriteComparison = comparison{
		stage:    "post-write SI verification read",
		mismatch: "SI post-write bytes differ from exact stock target or saved prior tail",
		progress: "SI post-write exact verification",
	}
)

// compareFlash reads the whole flash and compares it with want page by page.
// Each buffer is prefilled with the expected bytes XOR a mask, so a byte that
// the transfer left untouched cannot pass. A retryable error restarts the
// comparison from address zero with another mask. A differing byte is final.
func compareFlash(
	ctx context.Context,
	xfer exchange,
	check func() error,
	identity *loaderIdentity,
	want []byte,
	retryable func(error) bool,
	texts comparison,
) error {
	if len(want) != physicalFlashSize || *identity == (loaderIdentity{}) {
		return errors.New("missing full verified SI source or original loader identity")
	}

	verify := func() error { return verifyLoaderBinding(ctx, xfer, check, identity) }
	if err := verify(); err != nil {
		return err
	}

	pass := 0

	_, err := readOnlyRetry(ctx, func() ([]byte, error) {
		mask := byte(0xa5)
		if pass > 0 {
			mask = 0x5a
		}

		pass++

		page := make([]byte, 256)
		for off := 0; off < len(want); off += len(page) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}

			expected := want[off : off+len(page)]
			for i, v := range expected {
				page[i] = v ^ mask
			}

			if err := xfer(ctx, false, loaderCDB(opFlashRead, uint32(off), 256, nil), page); err != nil {
				return nil, fmt.Errorf("%s at %#x: %w", texts.stage, off, err)
			}

			if !bytes.Equal(page, expected) {
				return nil, fmt.Errorf("%s at page %#x", texts.mismatch, off)
			}

			if (off+len(page))%(64*1024) == 0 {
				fmt.Fprintf(messages, "%s: %d / %d KiB.\n", texts.progress, (off+len(page))/1024, len(want)/1024)
			}
		}

		return nil, nil
	}, retryable, verify)
	if err != nil {
		return err
	}

	return verify()
}

// readFlash reads the whole flash twice and returns it if both passes agree.
func readFlash(ctx context.Context, xfer exchange) ([]byte, error) {
	read := func() ([]byte, error) {
		data := make([]byte, physicalFlashSize)
		for i := 0; i < len(data); i += 256 {
			if err := xfer(ctx, false, loaderCDB(opFlashRead, uint32(i), 256, nil), data[i:i+256]); err != nil {
				return nil, fmt.Errorf("read flash at %#x: %w", i, err)
			}
		}

		return data, nil
	}

	first, err := read()
	if err != nil {
		return nil, err
	}

	second, err := read()
	if err != nil {
		return nil, err
	}

	if !bytes.Equal(first, second) {
		return nil, errors.New("two full SI reads differ")
	}

	fmt.Fprintf(messages, "Two %d-byte SI reads match, SHA-256 %x.\n", len(first), sha256.Sum256(first))

	return first, nil
}

// readFlashCanary reads the whole flash twice into buffers prefilled with
// different bytes. Unlike compareFlash it does not know the contents, so a
// byte that a transfer left untouched shows up as a difference of the passes.
func readFlashCanary(ctx context.Context, xfer exchange) ([]byte, error) {
	read := func(canary byte) ([]byte, error) {
		data := bytes.Repeat([]byte{canary}, physicalFlashSize)
		for i := 0; i < len(data); i += 256 {
			if err := xfer(ctx, false, loaderCDB(opFlashRead, uint32(i), 256, nil), data[i:i+256]); err != nil {
				return nil, fmt.Errorf("backup read flash at %#x: %w", i, err)
			}

			if (i+256)%(64*1024) == 0 {
				fmt.Fprintf(messages, "SI backup pass %d: %d / %d KiB read.\n", map[bool]int{true: 1, false: 2}[canary == 0xa5], (i+256)/1024, len(data)/1024)
			}
		}

		return data, nil
	}

	first, err := read(0xa5)
	if err != nil {
		return nil, err
	}

	second, err := read(0x5a)
	if err != nil {
		return nil, err
	}

	if !bytes.Equal(first, second) {
		return nil, errors.New("two full SI reads differ (including prefilled read buffers)")
	}

	return first, nil
}

// readPhysicalFlash starts the loader and reads the whole flash.
func readPhysicalFlash(ctx context.Context, loader []byte, xfer exchange) ([]byte, error) {
	if err := prepareLoader(ctx, loader, xfer); err != nil {
		return nil, err
	}

	return readFlash(ctx, xfer)
}

// saveFlash writes data to a new file. It refuses to overwrite.
func saveFlash(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	if _, err := f.Write(data); err != nil {
		return err
	}

	return f.Sync()
}
