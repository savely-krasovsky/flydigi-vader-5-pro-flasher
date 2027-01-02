package update

import (
	"context"
	"errors"
	"fmt"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
)

// errNotActivated marks failures before the new image was marked as valid.
var errNotActivated = errors.New("the controller keeps its old Main image")

func (u *updater) programMain(ctx context.Context, s *device.Session, w mainloader.Waiter, img *firmware.Image, legacy bool) error {
	ctx, cancel := context.WithTimeout(ctx, mainloader.Timeout)
	defer cancel()

	fmt.Fprintln(u.out, "Switching Main to loader mode. Nothing is written yet.")

	acked, err := device.RequestMode(ctx, s.Config, 0, legacy, legacy)
	if err != nil {
		return fmt.Errorf("%w: Main mode: %w", errNotActivated, err)
	}

	if !acked {
		fmt.Fprintln(u.out, "Main did not confirm the switch. Waiting for its loader on the same USB port.")
	}

	// The normal USB device is about to disappear.
	s.Close()

	l, err := w.Wait(ctx)
	if err != nil {
		return fmt.Errorf("%w: Main loader: %w", errNotActivated, err)
	}
	defer l.Close()

	fmt.Fprintln(u.out, "Main is in loader mode. Writing the spare slot; the running image stays until it is verified.")

	if err := mainloader.Stage(ctx, l, img, u.out); err != nil {
		return fmt.Errorf("%w: %w", errNotActivated, err)
	}

	if err := mainloader.Activate(ctx, l, img); err != nil {
		return err
	}

	// The reset can cut off its own reply. The restarted controller decides.
	if err := mainloader.Restart(l); err != nil {
		fmt.Fprintf(u.out, "Restart request: %v. Waiting for the controller.\n", err)
	}

	return nil
}
