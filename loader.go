package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// The Main firmware contains its own USB loader. Update mode 0 connects it to
// the cable instead of the radio chip. The loader writes to a spare flash slot
// and the boot code installs that copy after a reset.
const (
	// Report ID, two-byte length and 60 bytes of data. Shorter reports are
	// padded to this size on the wire.
	loaderReportSize = 63
	loaderChunk      = 60

	// The firmware leaves update mode unconditionally after 120 seconds.
	loaderTimeout = 110 * time.Second

	// The loader runs a SET report after it has acknowledged it. The record
	// takes a page erase, and a request that arrives during it is refused.
	recordPause = 500 * time.Millisecond
)

// USB descriptors of the loader. ST's 0483:5720 alone does not identify it.
var (
	loaderDevice = []byte{18, 1, 0, 2, 0, 0, 0, 64, 0x83, 0x04, 0x20, 0x57, 0, 2, 1, 2, 3, 1}
	loaderConfig = []byte{
		9, 2, 27, 0, 1, 1, 0, 0xc0, 0,
		9, 4, 0, 0, 0, 3, 0, 0, 0,
		9, 0x21, 0x10, 1, 0, 1, 0x22, 103, 0,
	}
	loaderDescriptor = buildLoaderDescriptor()
)

func buildLoaderDescriptor() []byte {
	b := []byte{0x06, 0xff, 0x00, 0x09, 1, 0xa1, 1}

	for i, size := range []byte{8, 62, 12, 4, 4} {
		id := byte(i + 1)
		b = append(b, 0x85, id, 0x09, id, 0x15, 0, 0x26, 0xff, 0, 0x75, 8, 0x95, size, 0x85, id, 0x09, id, 0xb1, 0x82)
	}

	return append(b, 0xc0)
}

// loader exchanges feature reports that start with the report ID.
type loader interface {
	SendFeatureReport([]byte) error
	GetFeatureReport([]byte) (int, error)
	io.Closer
}

// loaderWaiter is created while the controller is still in normal mode.
type loaderWaiter interface {
	// wait returns the verified loader on the original USB port.
	wait(context.Context) (loader, error)
	io.Closer
}

// errNotActivated marks failures before the new image was marked as valid.
var errNotActivated = errors.New("the new Main image was not activated")

// crcMPEG2 is the CRC that the boot code expects: not reflected, no final XOR.
func crcMPEG2(p []byte) uint32 {
	crc := uint32(0xffffffff)
	for _, b := range p {
		crc ^= uint32(b) << 24
		for range 8 {
			if crc>>31 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}

	return crc
}

// activation is feature report 3: magic, CRC and length of the image.
func activation(img *image) []byte {
	b := []byte{3, 0xa5, 0xa5, 0xa5, 0xa5}
	b = le.AppendUint32(b, img.crc)

	return le.AppendUint32(b, uint32(len(img.data)))
}

// getFeature checks the length only. Byte zero of a reply may hold the ID of
// the previous report.
func getFeature(l loader, id byte, size int) ([]byte, error) {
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

// stage fills the spare slot and compares it with the image. The loader does
// not report erase and write errors, so only the readback can detect them.
func stage(ctx context.Context, l loader, img *image, log io.Writer) error {
	rewind := make([]byte, 9)
	rewind[0] = 1

	if err := l.SendFeatureReport(rewind); err != nil {
		return fmt.Errorf("set address: %w", err)
	}

	if err := l.SendFeatureReport(le.AppendUint32([]byte{4}, uint32(len(img.data)))); err != nil {
		return fmt.Errorf("erase: %w", err)
	}

	next := 10
	progress := func(done int) {
		for ; next <= 100 && done*100/(2*len(img.data)) >= next; next += 10 {
			fmt.Fprintf(log, "Main write and readback: %d%%\n", next)
		}
	}

	for at := 0; at < len(img.data); at += loaderChunk {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("write at 0x%05x: %w", at, err)
		}

		p := make([]byte, loaderReportSize)
		n := copy(p[3:], img.data[at:])
		p[0], p[1] = 2, byte(n)

		if err := l.SendFeatureReport(p); err != nil {
			return fmt.Errorf("write at 0x%05x: %w", at, err)
		}

		progress(at + n)
	}

	if err := l.SendFeatureReport(rewind); err != nil {
		return fmt.Errorf("set readback address: %w", err)
	}

	for at := 0; at < len(img.data); at += loaderChunk {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("readback at 0x%05x: %w", at, err)
		}

		b, err := getFeature(l, 2, loaderReportSize)
		if err != nil {
			return fmt.Errorf("readback at 0x%05x: %w", at, err)
		}

		want := img.data[at:min(len(img.data), at+loaderChunk)]
		if !bytes.HasPrefix(b[3:], want) {
			return fmt.Errorf("readback at 0x%05x does not match the image", at)
		}

		progress(len(img.data) + at + len(want))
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

func activate(ctx context.Context, l loader, img *image) error {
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

func (u *updater) programMain(ctx context.Context, s *session, w loaderWaiter, img *image, legacy bool) error {
	ctx, cancel := context.WithTimeout(ctx, loaderTimeout)
	defer cancel()

	acked, err := requestModeWith(ctx, s.config, 0, legacy, legacy)
	if err != nil {
		return fmt.Errorf("%w: Main mode: %w", errNotActivated, err)
	}

	if !acked {
		fmt.Fprintln(u.out, "Main 7.1.5.4 did not acknowledge the mode switch; waiting for the loader on the same USB port.")
	}

	// The normal USB device is about to disappear.
	s.close()

	l, err := w.wait(ctx)
	if err != nil {
		return fmt.Errorf("%w: Main loader: %w", errNotActivated, err)
	}
	defer l.Close()

	fmt.Fprintln(u.out, "Main loader found. Writing the spare slot.")

	if err := stage(ctx, l, img, u.out); err != nil {
		return fmt.Errorf("%w: %w", errNotActivated, err)
	}

	if err := activate(ctx, l, img); err != nil {
		return err
	}

	// The reset can cut off its own reply. The restarted controller decides.
	if err := restart(l); err != nil {
		fmt.Fprintf(u.out, "Loader disconnected during reset (%v).\n", err)
	}

	return nil
}

// restart ends update mode at once. It writes nothing to the flash.
func restart(l loader) error {
	return l.SendFeatureReport([]byte{5, 0xa5, 0xa5, 0xa5, 0xa5})
}
