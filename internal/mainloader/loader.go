package mainloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"runtime"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

var le = binary.LittleEndian

// The Main firmware contains its own USB loader. Update mode 0 connects it to
// the cable instead of the radio chip. The loader writes to a spare flash slot
// and the boot code installs that copy after a reset.
const (
	// Report ID, two-byte length and 60 bytes of data. Shorter reports are
	// padded to this size on the wire.
	loaderReportSize = 63
	loaderChunk      = 60

	// The firmware leaves update mode unconditionally after 120 seconds.
	Timeout = 110 * time.Second

	// The loader runs a SET report after it has acknowledged it. The record
	// takes a page erase, and a request that arrives during it is refused.
	recordPause = 500 * time.Millisecond
)

// Loader exchanges feature reports that start with the report ID.
type Loader interface {
	SendFeatureReport([]byte) error
	GetFeatureReport([]byte) (int, error)
	io.Closer
}

// Waiter is created while the controller is still in normal mode.
type Waiter interface {
	// Wait returns the verified loader on the original USB port.
	Wait(context.Context) (Loader, error)
	io.Closer
}

// activation is feature report 3: magic, CRC and length of the image.
func activation(img *firmware.Image) []byte {
	b := []byte{3, 0xa5, 0xa5, 0xa5, 0xa5}
	b = le.AppendUint32(b, img.CRC)

	return le.AppendUint32(b, uint32(len(img.Data)))
}

// getFeature checks the length only. Byte zero of a reply may hold the ID of
// the previous report.
func getFeature(l Loader, id byte, size int) ([]byte, error) {
	b := make([]byte, size)
	b[0] = id

	n, err := l.GetFeatureReport(b)
	if err != nil {
		return nil, err
	}

	if n != size {
		return nil, fmt.Errorf("unexpected loader report size %d", n)
	}

	return b, nil
}

// Stage fills the spare slot and compares it with the image. The loader does
// not report erase and write errors, so only the readback can detect them.
func Stage(ctx context.Context, l Loader, img *firmware.Image, log io.Writer) error {
	// Diagnostic-only wrapper; other platforms, activation and restart retain
	// the identical original sequence. No retries or cursor changes on failure.
	if runtime.GOOS == "windows" {
		l = &stageDiagnosticLoader{Loader: l, ctx: ctx, log: log, started: time.Now()}
	}

	return stage(ctx, l, img, log)
}

// StageLegacy7154Preview5 is a separately scoped experimental Windows path.
// Only the exact published Preview 5 Main can use it. The caller has verified
// source Main 7.1.5.4, SI 3.6.0.5 and RF 1.0.4.8 before entering the loader.
// Other platforms or images retain the ordinary diagnostic-only path.
func StageLegacy7154Preview5(ctx context.Context, l Loader, img *firmware.Image, log io.Writer) error {
	const targetSHA = "335c14759d8fbdb09195fa5b933f5a0a32dff671126f956eba1cbe18f4ea8443"
	if runtime.GOOS != "windows" || img == nil || img.Target != firmware.Main || fmt.Sprintf("%x", sha256.Sum256(img.Data)) != targetSHA || img.Digest != sha256.Sum256(img.Data) {
		return Stage(ctx, l, img, log)
	}

	fmt.Fprintln(log, "Experimental Main recovery: exact 7154 source identity and Preview 5 target; at most 2 retries per packet, 32 total; guarded cursor checks; at most 2 read-only cursor retries per failed probe, 16 total; full readback unchanged.")

	return stage(ctx, &stageDiagnosticLoader{Loader: l, ctx: ctx, log: log, started: time.Now(), allowRecovery: true}, img, log)
}

func stage(ctx context.Context, l Loader, img *firmware.Image, log io.Writer) error {
	rewind := make([]byte, 9)
	rewind[0] = 1

	if err := l.SendFeatureReport(rewind); err != nil {
		return fmt.Errorf("set address: %w", err)
	}

	if err := l.SendFeatureReport(le.AppendUint32([]byte{4}, uint32(len(img.Data)))); err != nil {
		return fmt.Errorf("erase: %w", err)
	}

	next := 10
	progress := func(done int) {
		for ; next <= 100 && done*100/(2*len(img.Data)) >= next; next += 10 {
			fmt.Fprintf(log, "Main write and readback: %d%%\n", next)
		}
	}

	for at := 0; at < len(img.Data); at += loaderChunk {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("write at 0x%05x: %w", at, err)
		}

		p := make([]byte, loaderReportSize)
		n := copy(p[3:], img.Data[at:])
		p[0], p[1] = 2, byte(n)

		if err := l.SendFeatureReport(p); err != nil {
			return fmt.Errorf("write at 0x%05x: %w", at, err)
		}

		progress(at + n)
	}

	if err := l.SendFeatureReport(rewind); err != nil {
		return fmt.Errorf("set readback address: %w", err)
	}

	for at := 0; at < len(img.Data); at += loaderChunk {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("readback at 0x%05x: %w", at, err)
		}

		b, err := getFeature(l, 2, loaderReportSize)
		if err != nil {
			return fmt.Errorf("readback at 0x%05x: %w", at, err)
		}

		want := img.Data[at:min(len(img.Data), at+loaderChunk)]
		if !bytes.HasPrefix(b[3:], want) {
			return fmt.Errorf("readback at 0x%05x does not match the image", at)
		}

		progress(len(img.Data) + at + len(want))
	}

	return ctx.Err()
}

// pause waits unless the context ends first.
func pause(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

func Activate(ctx context.Context, l Loader, img *firmware.Image) error {
	flag := activation(img)
	if err := l.SendFeatureReport(flag); err != nil {
		return fmt.Errorf("activate: %w", err)
	}

	pause(ctx, recordPause)

	b, err := getFeature(l, 3, len(flag))
	if err != nil {
		// A refused request leaves the loader ready for the next one.
		pause(ctx, recordPause)

		b, err = getFeature(l, 3, len(flag))
	}

	if err != nil {
		return fmt.Errorf("activation readback: %w", err)
	}

	if !bytes.Equal(b[1:], flag[1:]) {
		return errors.New("activation readback does not match")
	}

	return nil
}

// Restart ends update mode at once. It writes nothing to the flash.
func Restart(l Loader) error {
	return l.SendFeatureReport([]byte{5, 0xa5, 0xa5, 0xa5, 0xa5})
}
