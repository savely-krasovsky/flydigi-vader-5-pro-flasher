package si

import (
	"context"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/usb"
)

// controllerOps are the steps that find and identify the wired controller.
type controllerOps struct {
	idle     func() error
	lock     func() (func(), error)
	discover func() (device.Attachment, error)
	open     func(device.Attachment) (*device.Session, error)
	probe    func(context.Context, *device.Session) (device.Identity, error)
}

var realController = controllerOps{
	idle:     device.EnsureIdle,
	lock:     usb.Lock,
	discover: device.Discover,
	open:     device.Open,
	probe:    device.Probe,
}

// controller is the wired F5 in its normal mode, identified under the USB
// lock. Every SI operation starts from it.
type controller struct {
	at      device.Attachment
	session *device.Session
	id      device.Identity

	discover func() (device.Attachment, error)
	unlock   func()
}

// identifyController takes the USB lock, opens the wired controller and reads
// its versions. The caller calls close, also after a failed operation.
func identifyController(ctx context.Context, ops controllerOps) (*controller, error) {
	if err := ops.idle(); err != nil {
		return nil, err
	}

	unlock, err := ops.lock()
	if err != nil {
		return nil, err
	}

	c := &controller{discover: ops.discover, unlock: unlock}

	if c.at, err = ops.discover(); err != nil {
		c.close()

		return nil, err
	}

	if c.session, err = ops.open(c.at); err != nil {
		c.session = nil
		c.close()

		return nil, err
	}

	if c.id, err = ops.probe(ctx, c.session); err != nil {
		c.close()

		return nil, err
	}

	return c, nil
}

// stillAttached tells whether the controller is where it was identified.
// It is asked right before the switch to the BR23 loader.
func (c *controller) stillAttached() bool {
	now, err := c.discover()

	return err == nil && now == c.at
}

// close ends the session and then releases the USB lock.
func (c *controller) close() {
	if c.session != nil {
		c.session.Close()
	}

	c.unlock()
}
