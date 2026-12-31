package si

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

var le = binary.LittleEndian

const (
	loaderSHA256      = "7384429e33ee1f340fbffe46aa928a0099c163e1374a40f6f9f27468a6f16ddf"
	loaderSize        = 11264
	physicalFlashSize = 524288
)

// Public jl-uboot-tool protocol and user-supplied BR23 loader blob.
// No DLL execution or extraction, and no loader binary in the builds: the
// copy in internal/testkit/testdata is only read by the tests.
// Host side uses only the explicitly tagged, independently verified commands.
type exchange func(context.Context, bool, [16]byte, []byte) error

func loaderCDB(op uint16, address uint32, size uint16, data []byte) [16]byte {
	var c [16]byte
	for i := range c {
		c[i] = 0xff
	}

	binary.BigEndian.PutUint16(c[:2], op)

	switch op {
	case 0xfb06, 0xfd07, 0xfd05, 0xfb08, 0xfb04:
		binary.BigEndian.PutUint32(c[2:6], address)
		binary.BigEndian.PutUint16(c[6:8], size)

		if op == 0xfb06 || op == 0xfb04 {
			c[8] = 0
			le.PutUint16(c[9:11], firmware.UFWCRC(data))
		}
	case 0xfb01, 0xfc0c:
		binary.BigEndian.PutUint32(c[2:6], address)
	}

	return c
}

func verifyOpenLoader(blob []byte) error {
	if len(blob) != loaderSize || fmt.Sprintf("%x", sha256.Sum256(blob)) != loaderSHA256 {
		return errors.New("unverified local BR23 loader blob")
	}

	return nil
}

// Only the exact NOR identities observed with the pinned BR23 loader and
// validated factory SI layouts are accepted.  First-batch controller reports
// raw 13 70 cd 00; the originally supported batch reports 13 71 cd 00. A
// controller with raw 13 60 85 00 was backed up and updated on Windows with
// this check patched out (issue #8). All three report 512 KiB.
// This does not relax the loader checksum, physical flash size, source digest,
// target image, readback or transport guards.
func validateNORIdentity(reply []byte) error {
	if len(reply) != 16 {
		return fmt.Errorf("unexpected target NOR identity response length %d (want 16)", len(reply))
	}

	id := le.Uint32(reply[4:8])
	if !bytes.Equal(reply[:2], []byte{0xfc, 0x0a}) || reply[2] != 3 || (id != 0xcd7113 && id != 0xcd7013 && id != 0x856013) {
		return fmt.Errorf("unexpected target flash type or ID: opcode %x, type %d, ID %#08x (raw %x)", reply[:2], reply[2], id, reply[4:8])
	}

	return nil
}

// Upload only a pinned, publicly distributed RAM loader, verify each packet,
// and check the NOR identity. It issues no erase, program or key writes itself.
func prepareLoader(ctx context.Context, loader []byte, xfer exchange) error {
	if err := verifyOpenLoader(loader); err != nil {
		return err
	}

	if xfer == nil {
		return errors.New("missing SI transport")
	}

	for i := 0; i < len(loader); i += 512 {
		a := loaderAddress + uint32(i)

		b := bytes.Clone(loader[i : i+512])
		if err := xfer(ctx, true, loaderCDB(0xfb06, a, 512, b), b); err != nil {
			return fmt.Errorf("RAM loader write at %#x: %w", a, err)
		}

		back := make([]byte, 512)
		if err := xfer(ctx, false, loaderCDB(0xfd07, a, 512, nil), back); err != nil {
			return fmt.Errorf("RAM loader readback at %#x: %w", a, err)
		}

		if !bytes.Equal(b, back) {
			return fmt.Errorf("RAM loader readback mismatch at %#x; no jump", a)
		}
	}

	reply := make([]byte, 16)
	if err := xfer(ctx, false, loaderCDB(0xfb08, loaderAddress, 1, nil), reply); err != nil {
		return fmt.Errorf("RAM loader jump: %w", err)
	}

	if !bytes.Equal(reply[:2], []byte{0xfb, 0x08}) {
		return errors.New("unexpected RAM loader jump response")
	}

	if err := verifyRunningLoader(ctx, xfer); err != nil {
		return err
	}

	fmt.Println("Verified public BR23 RAM loader readback, NOR identity and buffer.")

	return nil
}

type loaderIdentity struct{ norID, bufferSize uint32 }

func queryLoader(ctx context.Context, xfer exchange) (loaderIdentity, error) {
	var id loaderIdentity

	reply := make([]byte, 16)
	if err := xfer(ctx, false, loaderCDB(0xfc0a, 0, 0, nil), reply); err != nil {
		return id, err
	}

	if err := validateNORIdentity(reply); err != nil {
		return id, fmt.Errorf("%w; read refused", err)
	}

	id.norID = le.Uint32(reply[4:8])
	clear(reply)

	if err := xfer(ctx, false, loaderCDB(0xfc14, 0, 0, nil), reply); err != nil {
		return id, err
	}

	if !bytes.Equal(reply[:2], []byte{0xfc, 0x14}) || binary.BigEndian.Uint32(reply[2:6]) < 256 {
		return id, errors.New("unexpected target USB buffer size")
	}

	id.bufferSize = binary.BigEndian.Uint32(reply[2:6])

	return id, nil
}

func verifyRunningLoader(ctx context.Context, xfer exchange) error {
	_, err := queryLoader(ctx, xfer)
	return err
}

func readPrewriteCanary(ctx context.Context, xfer exchange, check func() error) ([]byte, error) {
	var identity loaderIdentity
	return readPrewriteBound(ctx, xfer, check, &identity, retryablePrewriteRead)
}

// Track the exact same queried NOR identity and buffer across the original
// and post-confirmation reads as well as a single safe retry. An empty value
// is populated only on the first successful identity query. No mutation may
// occur in this function; the production caller invokes it before enabling.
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

// The original source already has two independent matching full reads and
// an atomic read-back-verified backup. Before erase/program we need one
// fresh complete comparison to THAT exact source. Fill each incoming byte
// with its own expected byte XOR a nonzero mask; an untouched/partial byte
// cannot equal the expected byte. No extra full pass is needed to detect
// stale prefill, since unlike the initial discovery we know every expected
// byte. On a transient error start again from address zero with a different
// nonzero mask. A single mismatched byte is an immediate refusal, no retry.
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

func compareFlash(
	ctx context.Context,
	xfer exchange,
	check func() error,
	identity *loaderIdentity,
	before []byte,
	retryable func(error) bool,
	c comparison,
) error {
	if len(before) != physicalFlashSize || *identity == (loaderIdentity{}) {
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
		for off := 0; off < len(before); off += len(page) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}

			expected := before[off : off+len(page)]
			for i, v := range expected {
				page[i] = v ^ mask
			}

			if err := xfer(ctx, false, loaderCDB(0xfd05, uint32(off), 256, nil), page); err != nil {
				return nil, fmt.Errorf("%s at %#x: %w", c.stage, off, err)
			}

			if !bytes.Equal(page, expected) {
				return nil, fmt.Errorf("%s at page %#x", c.mismatch, off)
			}

			if (off+len(page))%(64*1024) == 0 {
				fmt.Printf("%s: %d / %d KiB.\n", c.progress, (off+len(page))/1024, len(before)/1024)
			}
		}

		return nil, nil
	}, retryable, verify)
	if err != nil {
		return err
	}

	return verify()
}

func readFlash(ctx context.Context, xfer exchange) ([]byte, error) {
	read := func() ([]byte, error) {
		data := make([]byte, physicalFlashSize)
		for i := 0; i < len(data); i += 256 {
			if err := xfer(ctx, false, loaderCDB(0xfd05, uint32(i), 256, nil), data[i:i+256]); err != nil {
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

	fmt.Printf("Two %d-byte SI reads match, SHA-256 %x.\n", len(first), sha256.Sum256(first))

	return first, nil
}

// Unlike the flash path, standalone backup may legitimately see unknown
// content. Opposite prefill canaries catch untouched or partial read buffers
// even if a vendor residual quirk reports a successful full transfer.
func readFlashCanary(ctx context.Context, xfer exchange) ([]byte, error) {
	read := func(canary byte) ([]byte, error) {
		data := bytes.Repeat([]byte{canary}, physicalFlashSize)
		for i := 0; i < len(data); i += 256 {
			if err := xfer(ctx, false, loaderCDB(0xfd05, uint32(i), 256, nil), data[i:i+256]); err != nil {
				return nil, fmt.Errorf("backup read flash at %#x: %w", i, err)
			}

			if (i+256)%(64*1024) == 0 {
				fmt.Printf("SI backup pass %d: %d / %d KiB read.\n", map[bool]int{true: 1, false: 2}[canary == 0xa5], (i+256)/1024, len(data)/1024)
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

func readPhysicalFlash(ctx context.Context, loader []byte, xfer exchange) ([]byte, error) {
	if err := prepareLoader(ctx, loader, xfer); err != nil {
		return nil, err
	}

	return readFlash(ctx, xfer)
}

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
