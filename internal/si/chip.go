package si

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

// Every SI operation starts the same way. It takes the wired controller and
// switches its SI chip to BR23 mode, or, without a controller, takes the one
// SI chip that is in BR23 mode already: an earlier run was interrupted there.
// It ends the same way too: the firmware of the chip is started and the
// controller is awaited.

const restartHint = "the SI chip is still in loader mode; run the command again, or `si restart` to start its firmware"

// switchFrame is the legacy report that switches the SI chip to BR23 mode:
// command 0x1f with argument 2, the checksum right after it, report ID 0 in
// front.
func switchFrame() []byte {
	b := make([]byte, 33)
	copy(b, []byte{0, 0x5a, 0xa5, 0x1f, 3, 2, 0x24})

	return b
}

// entryFrame is the report that switches the SI chip to BR23 mode. Main
// 7.1.x takes the legacy frame; later ones have the checksum in byte 31.
func entryFrame(id device.Identity) []byte {
	if device.LegacyMain(id.Main) {
		return switchFrame()
	}

	frame := device.ConfigFrame(0x1f, 2)

	return frame[:]
}

// CheckController tells whether the SI chip of this controller can be
// reached: the entry was run with these versions of Main and of the radio.
func CheckController(at device.Attachment, id device.Identity) error {
	switch {
	case at.Kind != firmware.RF:
		return errors.New("SI needs the controller on a cable, without the receiver")
	case id.Version != rfVersion:
		return fmt.Errorf(
			"SI access was tested with RF 1.0.4.8, and this controller has RF %s; update the radio first with `flash`",
			firmware.FormatVersion(id.Version),
		)
	case id.Main != mainLegacy && id.Main != mainCurrent:
		return fmt.Errorf(
			"SI access was tested with Main 7.1.5.4 and 7.2.2.8, and this controller has Main %s",
			firmware.FormatVersion(id.Main),
		)
	}

	return nil
}

// chipOps are the steps of an SI operation that touch a device.
type chipOps struct {
	controller controllerOps
	// findLoader returns the port of the only SI chip in BR23 mode.
	findLoader func() (string, error)
	enter      func(context.Context, *device.Session, device.Identity) error
	access     deviceAccess
	reset      func(context.Context, string) error
	wait       func(ctx context.Context, c *chip, si uint16) error
}

var realChip = chipOps{
	controller: realController,
	findLoader: findLoaderPort,
	enter:      enterLoaderMode,
	access:     withDeviceLocked,
	reset:      resetLoaderLocked,
	wait:       waitController,
}

// enterLoaderMode switches the SI chip to BR23 mode and waits for its disk.
func enterLoaderMode(ctx context.Context, session *device.Session, id device.Identity) error {
	frame := entryFrame(id)

	return enterBR23With(ctx, session, func(ctx context.Context, session *device.Session) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()

		return device.Write(ctx, session.Config, frame)
	})
}

// chip is the SI chip of one controller, found under the USB lock.
type chip struct {
	ops      chipOps
	location string
	// ctrl is the controller in its normal mode. It is nil for a chip that
	// was found in BR23 mode, whose controller could not be asked anything.
	ctrl *controller
	// running tells that the loader may run already.
	running bool
	unlock  func()
}

// findChip identifies the wired controller or, if there is none, the SI chip
// that is already in BR23 mode. The caller calls close.
func findChip(ctx context.Context, ops chipOps) (*chip, error) {
	ctrl, err := identifyController(ctx, ops.controller)
	if err == nil {
		if err = CheckController(ctrl.at, ctrl.id); err != nil {
			ctrl.close()

			return nil, err
		}

		fmt.Fprintf(
			messages,
			"Controller at %s: Main %s, SI %s, RF %s.\n",
			ctrl.at.Location,
			firmware.FormatVersion(ctrl.id.Main),
			firmware.FormatVersion(ctrl.id.SI),
			firmware.FormatVersion(ctrl.id.Version),
		)

		return &chip{ops: ops, location: ctrl.at.Location, ctrl: ctrl, unlock: func() {}}, nil
	}

	if !errors.Is(err, device.ErrNotFound) {
		return nil, err
	}

	unlock, lockErr := ops.controller.lock()
	if lockErr != nil {
		return nil, lockErr
	}

	location, findErr := ops.findLoader()
	if findErr != nil {
		unlock()

		return nil, fmt.Errorf("%w, and no SI chip in loader mode either (%v); connect the controller with a cable", err, findErr)
	}

	fmt.Fprintf(messages, "No controller answers, but its SI chip is in loader mode at %s. Continuing with it.\n", location)

	return &chip{ops: ops, location: location, running: true, unlock: unlock}, nil
}

// close ends the session with the controller and releases the USB lock.
func (c *chip) close() {
	if c.ctrl != nil {
		c.ctrl.close()
	}

	c.unlock()
}

// enter switches the chip to BR23 mode, unless it was found there.
func (c *chip) enter(ctx context.Context) error {
	if c.ctrl == nil {
		return nil
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if !c.ctrl.stillAttached() {
		return errors.New("the controller was reconnected; nothing was done")
	}

	fmt.Fprintln(messages, "Switching the SI chip to loader mode. Nothing is written yet.")

	if err := c.ops.enter(ctx, c.ctrl.session, c.ctrl.id); err != nil {
		return fmt.Errorf(
			"the SI chip did not enter loader mode; nothing was written to flash; "+
				"the controller restarts by itself within two minutes, then run inspect: %w",
			err,
		)
	}

	c.ctrl.session.Close()

	return nil
}

// startLoader makes sure that the pinned loader runs. A chip that was found
// in BR23 mode may run it already, and then it is not uploaded again.
func startLoader(ctx context.Context, loader []byte, xfer exchange, running bool) error {
	if running && verifyRunningLoader(ctx, xfer) == nil {
		fmt.Fprintln(messages, "The SI loader is already running.")

		return nil
	}

	return prepareLoader(ctx, loader, xfer)
}

// finish ends an operation on a chip in loader mode. After a success and
// after a refusal that left the flash alone it starts the firmware and waits
// for the controller, which has to report SI version si unless that is zero.
// Any other failure leaves the chip as it is: written says whether the flash
// may have changed.
func (c *chip) finish(ctx context.Context, failure error, written bool, si uint16) error {
	var refusal *preWriteRefusal

	switch {
	case failure == nil || nothingToWrite(failure):
	case errors.As(failure, &refusal) && ctx.Err() == nil:
		fmt.Fprintln(messages, "Nothing was written. Starting the SI firmware again.")
	case written:
		return failure
	default:
		return fmt.Errorf("%w; nothing was written to flash; %s", failure, restartHint)
	}

	fmt.Fprintln(messages, "Starting the SI firmware and waiting for the controller, up to a minute.")

	// The chip may leave USB before it answers, so an error is only reported.
	// What counts is the controller that comes back.
	if err := c.ops.reset(ctx, c.location); err != nil {
		fmt.Fprintf(messages, "Restart request: %v. Waiting for the controller.\n", err)
	}

	waitErr := c.ops.wait(ctx, c, si)

	switch {
	case failure == nil && written && waitErr != nil:
		return fmt.Errorf("the image was written and verified, but %w", waitErr)
	case failure == nil || nothingToWrite(failure):
	case waitErr != nil:
		return fmt.Errorf("%w; nothing was written to flash; %w", failure, waitErr)
	default:
		return fmt.Errorf("%w; nothing was written to flash and the controller is back", failure)
	}

	return waitErr
}

// waitController waits up to a minute for the controller on the port of the
// chip. A controller that was identified before has to come back as the same
// board with the same Main and radio.
func waitController(ctx context.Context, c *chip, si uint16) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var last error

	for {
		id, err := probeAt(ctx, c.location)
		if err == nil {
			err = sameController(c, id, si)
			if errors.Is(err, errOtherBoard) {
				return err
			}
		}

		if err == nil {
			fmt.Fprintf(
				messages,
				"The controller is back: Main %s, SI %s, RF %s.\n",
				firmware.FormatVersion(id.Main),
				firmware.FormatVersion(id.SI),
				firmware.FormatVersion(id.Version),
			)

			return nil
		}

		last = err

		select {
		case <-ctx.Done():
			return fmt.Errorf(
				"the controller did not come back within a minute (last check: %v). "+
					"Move the mode switch to another position and back, then run inspect. "+
					"If the controller works but reports SI 0.0.0.0, the SI image does not start, "+
					"and it cannot be replaced over USB",
				last,
			)
		case <-time.After(time.Second):
		}
	}
}

var errOtherBoard = errors.New("another board came back on the port")

// sameController compares the controller that came back with the one that
// was identified, and its SI version with si unless that is zero.
func sameController(c *chip, id device.Identity, si uint16) error {
	if c.ctrl != nil {
		old := c.ctrl.id
		if id.UID != old.UID {
			return errOtherBoard
		}

		if id.Main != old.Main || id.Version != old.Version || id.CRC != old.CRC {
			return errors.New("the controller reports another Main or radio")
		}
	}

	if si != 0 && id.SI != si {
		return fmt.Errorf("SI reports %s, expected %s", firmware.FormatVersion(id.SI), firmware.FormatVersion(si))
	}

	return nil
}

// probeAt reads the identity of the wired controller at location.
func probeAt(ctx context.Context, location string) (device.Identity, error) {
	at, err := device.Discover()
	if err != nil {
		return device.Identity{}, err
	}

	if at.Location != location || at.Kind != firmware.RF {
		return device.Identity{}, errors.New("the device is on another port or is the receiver")
	}

	session, err := device.Open(at)
	if err != nil {
		return device.Identity{}, err
	}
	defer session.Close()

	return device.Probe(ctx, session)
}

// Restart starts the firmware of an SI chip that was left in loader mode and
// waits for the controller. It writes nothing to the flash.
func Restart(ctx context.Context) error {
	if err := preflightEntry(); err != nil {
		return err
	}

	return restart(ctx, realChip)
}

func restart(ctx context.Context, ops chipOps) error {
	if err := ops.controller.idle(); err != nil {
		return err
	}

	unlock, err := ops.controller.lock()
	if err != nil {
		return err
	}
	defer unlock()

	location, err := ops.findLoader()
	if err != nil {
		return fmt.Errorf("%w; if the controller is connected, run inspect", err)
	}

	c := &chip{ops: ops, location: location, running: true, unlock: func() {}}

	// The ROM cannot start the firmware, only the loader can.
	err = ops.access(ctx, location, func(xfer exchange, _ func(bool), _ func() error) error {
		return startLoader(ctx, loaderBlob, xfer, true)
	})
	if err != nil {
		return fmt.Errorf("the SI loader did not start; nothing was written to flash: %w", err)
	}

	return c.finish(ctx, nil, false, 0)
}

// LoaderPort returns the USB port of the only SI chip in loader mode.
func LoaderPort() (string, error) {
	release, err := usb.Lock()
	if err != nil {
		return "", err
	}
	defer release()

	return findLoaderPort()
}

// onlyLoaderPort picks the port of the SI chip in loader mode. With several
// of them the tool cannot tell which one is meant.
func onlyLoaderPort(ports []string) (string, error) {
	switch len(ports) {
	case 0:
		return "", errors.New("no SI chip in loader mode (BR23, 4C4A:2342) is connected")
	case 1:
		return ports[0], nil
	}

	return "", errors.New("several SI chips in loader mode are connected; leave one controller")
}

// LoaderInfo checks that the ROM or the loader of an SI chip in loader mode
// answers.
func LoaderInfo(ctx context.Context) error {
	location, err := LoaderPort()
	if err != nil {
		return err
	}

	return ProbeLoader(ctx, location)
}

// CheckRAM writes, reads and restores one block of RAM of an SI chip in
// loader mode.
func CheckRAM(ctx context.Context) error {
	location, err := LoaderPort()
	if err != nil {
		return err
	}

	return ProbeRAM(ctx, location)
}
