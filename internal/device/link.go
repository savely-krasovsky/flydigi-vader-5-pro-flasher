package device

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Link is how the program reaches the connected device. Every command finds
// the device, identifies it and waits for its return through one, and the
// tests replace its steps.
type Link struct {
	// Idle fails while a program that uses the controller is running.
	Idle     func() error
	Discover func() (Attachment, error)
	Open     func(Attachment) (*Session, error)
	Probe    func(context.Context, *Session) (Identity, error)
}

// USB is the link to the real device.
var USB = Link{Idle: EnsureIdle, Discover: Discover, Open: Open, Probe: Probe}

// Device is an open device in its normal mode with what it reported.
type Device struct {
	Attachment
	Session *Session
	ID      Identity
	link    Link
}

var errReconnected = errors.New("the device was reconnected during the command")

// Identify opens the only connected device and reads what it runs. The
// caller closes it.
func (l Link) Identify(ctx context.Context) (*Device, error) {
	at, err := l.Discover()
	if err != nil {
		return nil, err
	}

	return l.identify(ctx, at)
}

func (l Link) identify(ctx context.Context, at Attachment) (*Device, error) {
	s, err := l.Open(at)
	if err != nil {
		return nil, err
	}

	d := &Device{Attachment: at, Session: s, link: l}
	if d.ID, err = d.Probe(ctx); err != nil {
		d.Close()

		return nil, err
	}

	return d, nil
}

// Attached fails once the device is no longer where it was found.
func (d *Device) Attached() error {
	now, err := d.link.Discover()
	if err != nil {
		return err
	}

	if now != d.Attachment {
		return errReconnected
	}

	return nil
}

// Probe reads the identity again over the open session. An answer counts
// only if the device stayed where it was.
func (d *Device) Probe(ctx context.Context) (Identity, error) {
	if err := d.Attached(); err != nil {
		return Identity{}, err
	}

	id, err := d.link.Probe(ctx, d.Session)
	if err != nil {
		return id, err
	}

	return id, d.Attached()
}

// Close ends the session.
func (d *Device) Close() { d.Session.Close() }

// ReturnTimeout is how long a restarted device may take to answer again.
const ReturnTimeout = time.Minute

// ErrOtherDevice says that what came back after a restart is not the device
// that was identified before it.
var ErrOtherDevice = errors.New("another device came back")

// NotBackError says that the device did not answer as expected in time.
type NotBackError struct{ Last error }

func (e *NotBackError) Error() string {
	return fmt.Sprintf("the device did not come back within a minute (last check: %v)", e.Last)
}

// AwaitReturn waits for the device that was at old to answer again after a
// restart and returns what it reports. accept judges every answer: nil takes
// it, an ErrOtherDevice ends the wait, any other error means not yet.
func (l Link) AwaitReturn(ctx context.Context, old Attachment, accept func(Identity) error) (Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, ReturnTimeout)
	defer cancel()

	var last error

	for {
		select {
		case <-ctx.Done():
			return Identity{}, &NotBackError{Last: last}
		case <-time.After(time.Second):
		}

		id, err := l.answer(ctx, old)
		if err == nil {
			err = accept(id)
		}

		if err == nil {
			return id, nil
		}

		if errors.Is(err, ErrOtherDevice) {
			return Identity{}, err
		}

		last = err
	}
}

// answer identifies whatever is connected now, which has to be at old.
func (l Link) answer(ctx context.Context, old Attachment) (Identity, error) {
	at, err := l.Discover()
	if err != nil {
		return Identity{}, err
	}

	if at.Location != old.Location || at.Kind != old.Kind {
		return Identity{}, fmt.Errorf("%w: it is on another port, or the receiver instead of the controller", ErrOtherDevice)
	}

	d, err := l.identify(ctx, at)
	if err != nil {
		return Identity{}, err
	}
	defer d.Close()

	return d.ID, nil
}
