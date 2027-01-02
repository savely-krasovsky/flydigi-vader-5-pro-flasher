package device

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

var le = binary.LittleEndian

// Attachment is a connected device: its kind, USB port and HID paths.
type Attachment struct {
	Kind                          firmware.Target
	Location, configPath, OTAPath string
}

// Identity holds the board ID, the versions and the CRC of the active image of
// the connected radio chip.
type Identity struct {
	UID               [13]byte
	Main, SI, Version uint16
	CRC               uint32
}

// Describe names a device and what it runs, as every command shows it.
func Describe(a Attachment, id Identity) string {
	return fmt.Sprintf("Vader 5 Pro F5 at %s\n%s", a.Location, Versions(a, id))
}

// Versions lists what the chips of a device report.
func Versions(a Attachment, id Identity) string {
	return fmt.Sprintf(
		"Main %s, SI %s, %s %s, active CRC %08x",
		firmware.FormatVersion(id.Main),
		firmware.FormatVersion(id.SI),
		a.Kind,
		firmware.FormatVersion(id.Version),
		id.CRC,
	)
}

// Session is an open device.
type Session struct {
	Attachment
	Config, OTA port
	Close       func()
}

// LegacyMain reports whether Main speaks the 7.1.x variant of the protocol. It
// differs in the connection byte and in the reply to command 0x1f.
func LegacyMain(main uint16) bool { return main < 0x7200 }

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
func ConfigFrame(cmd byte, payload ...byte) [33]byte {
	req := [33]byte{0, 0x5a, 0xa5, cmd, byte(len(payload) + 2)}
	copy(req[5:], payload)
	req[32] = sum(req[3:32])

	return req
}

// Receiver 0.4.6.7 inserts its version into the information reply after Main
// has computed the checksum. Accept the checksum over the original zero bytes
// for that receiver only.
func legacyReceiverInfoChecksum(b []byte) bool {
	if len(b) != 32 || b[2] != 1 || b[3] != 1 || b[4] != 0 ||
		b[5] != 130 || b[12]>>4 != 4 || b[17] != 4 || b[18] != 0x67 {
		return false
	}

	main, err := bcd(b[15], b[16])
	if err != nil {
		return false
	}

	want := byte(1)
	if LegacyMain(main) {
		want = 2
	}

	if b[6] != want {
		return false
	}

	return b[31] == sum(b[2:31])-b[17]-b[18]
}

// configReplyOptional writes req and returns the matching reply frame after
// validating its size and checksum. It leaves the interpretation of the reply
// header and payload to the caller.
func configReplyOptional(ctx context.Context, d port, req [33]byte, allowMissingAck, legacyReceiverInfo bool) ([]byte, bool, error) {
	writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	err := Write(writeCtx, d, req[:])

	cancel()

	if err != nil {
		return nil, false, err
	}

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	for {
		b, err := read(readCtx, d)
		if err != nil {
			// Main 7.1.x can leave normal mode without sending the 0x1F
			// acknowledgement. The caller still has to find the verified loader
			// on the same USB port before doing anything else.
			if allowMissingAck && ctx.Err() == nil {
				return nil, false, nil
			}

			return nil, false, fmt.Errorf("command 0x%02x: %w", req[3], err)
		}

		if len(b) == 33 && b[0] == 0 {
			b = b[1:]
		}

		if len(b) < 3 || !bytes.Equal(b[:3], req[1:4]) {
			continue
		}

		if len(b) != 32 || (b[31] != sum(b[2:31]) &&
			(!legacyReceiverInfo || req[3] != 1 || !legacyReceiverInfoChecksum(b))) {
			return nil, false, fmt.Errorf("invalid response to command 0x%02x", req[3])
		}

		return b, true, nil
	}
}

func configQueryOptional(ctx context.Context, d port, cmd byte, allowMissingAck, legacyReceiverInfo bool, payload ...byte) ([]byte, bool, error) {
	b, acked, err := configReplyOptional(ctx, d, ConfigFrame(cmd, payload...), allowMissingAck, legacyReceiverInfo)
	if err != nil || !acked {
		return b, acked, err
	}

	if b[3] != 1 || b[4] != 0 {
		return nil, false, fmt.Errorf("invalid response to command 0x%02x", cmd)
	}

	return b, true, nil
}

func configQuery(ctx context.Context, d port, cmd byte, payload ...byte) ([]byte, error) {
	b, _, err := configQueryOptional(ctx, d, cmd, false, false, payload...)
	return b, err
}

// Probe reads the identity without entering update mode.
func Probe(ctx context.Context, s *Session) (Identity, error) {
	var id Identity

	h, _, err := configQueryOptional(ctx, s.Config, 1, false, s.Kind == firmware.Dongle)
	if err != nil {
		return id, err
	}

	if h[5] != 130 {
		return id, fmt.Errorf("expected Vader 5 Pro (130), got type %d", h[5])
	}

	id.Main, err = bcd(h[15], h[16])
	if err != nil {
		return id, err
	}

	// Informational only, so an odd value must not stop a query. It is zero
	// until the companion board has answered Main.
	id.SI = uint16(h[19])<<8 | uint16(h[20])

	// The F5 reports connection byte 0 on a cable and 1 over the receiver in
	// current firmware (Main 7.2.x). Legacy 7.1.x firmware used 1 and 2 for
	// the same two connections.
	legacy := LegacyMain(id.Main)
	i := 27

	switch s.Kind {
	case firmware.RF:
		want := byte(0)
		if legacy {
			want = 1
		}

		if h[6] != want {
			return id, fmt.Errorf(
				"expected wired F5 mode %d, got mode %d: the controller does not see the cable as its connection; "+
					"move the mode switch to another position and back, then retry",
				want,
				h[6],
			)
		}
	case firmware.Dongle:
		want := byte(1)
		if legacy {
			want = 2
		}

		if h[6] != want || h[12]>>4 != 4 {
			return id, errors.New("unexpected receiver mode or chip")
		}

		i = 17
	default:
		return id, errors.New("unknown OTA target")
	}

	id.Version, err = bcd(h[i], h[i+1])
	if err != nil {
		return id, err
	}

	u, err := configQuery(ctx, s.Config, 4)
	if err != nil {
		return id, err
	}

	copy(id.UID[:], u[5:18])

	if le.Uint16(id.UID[:]) != 0x2014 || bytes.Equal(id.UID[2:], make([]byte, 11)) ||
		bytes.Equal(id.UID[2:], bytes.Repeat([]byte{255}, 11)) || !bytes.Equal(u[18:31], make([]byte, 13)) {
		return id, errors.New("invalid board identity")
	}

	id.CRC, err = installedCRC(ctx, s.OTA)

	return id, err
}

// VENDOR_INFO reads the CRC stored at the end of the active image.
// This does not request update mode or read back the complete flash.
func installedCRC(ctx context.Context, d port) (uint32, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	p := report{5, 1}
	if err := Write(ctx, d, p[:]); err != nil {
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

// RequestMode starts the update mode of the Main (0) or radio (1)
// processor. Factory 7.1.5.4 Main drops its normal USB device as soon as it
// accepts mode 0, sometimes before its acknowledgement leaves the controller.
// Only a legacy Main switch may therefore continue without that reply; a
// rejection that is received is still terminal, and the loader waiter still
// requires the verified loader on the original USB port.
//
// The factory 7.1.5.4 0x1F handler in Main does not build a normal reply:
// it leaves the request in the buffer, so the dispatcher recomputes its
// checksum and returns the exact request echo, e.g.
// 5a a5 1f 03 01 ... checksum, instead of 5a a5 1f 01 00 ... checksum.
// Accept only that exact, checksummed echo and only from legacy Main.
func RequestMode(ctx context.Context, d port, component byte, legacy, allowMissingAck bool) (bool, error) {
	b, acked, err := configReplyOptional(ctx, d, ConfigFrame(0x1f, component), allowMissingAck, false)
	if err != nil {
		return false, err
	}

	if !acked {
		return false, nil
	}

	if b[3] == 1 && b[4] == 0 {
		if !bytes.Equal(b[5:31], make([]byte, 26)) {
			return false, fmt.Errorf("rejected (status %d)", b[5])
		}

		return true, nil
	}

	if legacy && b[3] == 3 && b[4] == component && bytes.Equal(b[5:31], make([]byte, 26)) {
		return true, nil
	}

	return false, fmt.Errorf("invalid response to command 0x1f")
}

// requestMode starts the update mode with a required acknowledgement. Legacy
// Main may answer 0x1F with its request echo; only Main mode may also proceed
// without any reply.
func (s *Session) requestMode(ctx context.Context, component byte, legacy, allowMissingAck bool) error {
	_, err := RequestMode(ctx, s.Config, component, legacy, allowMissingAck)
	return err
}

// Program updates a Telink chip. See updater.programMain for the Main one.
func (s *Session) Program(ctx context.Context, img *firmware.Image, out io.Writer, legacy bool) error {
	if s.Kind != img.Target {
		return errors.New("target mismatch")
	}

	stream := Reports(img.Data)

	switch s.Kind {
	case firmware.RF:
		if err := s.requestMode(ctx, 1, legacy, false); err != nil {
			return fmt.Errorf("RF mode: %w", err)
		}
	case firmware.Dongle:
		// The receiver accepts the same OTA reports directly on FFEE.
	default:
		return errors.New("unsupported target")
	}

	return transfer(ctx, s.OTA, stream, out)
}
