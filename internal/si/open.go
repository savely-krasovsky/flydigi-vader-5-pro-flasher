package si

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// The developer commands work on an SI chip whose firmware the tool cannot
// vouch for: a custom image on its way in, or whatever a failed experiment
// left behind on its way out. They do not ask the controller what it runs,
// because a broken SI cannot answer.

// OpenOptions are the inputs of FlashOpen.
type OpenOptions struct {
	Location string // USB port of the chip, which is already in BR23 mode
	Loader   string
	Target   string // factory UFW, or a custom one with Reference
	// Reference is the factory 3.6.0.5 UFW a custom target is checked against.
	Reference string
	Backup    string
	Confirm   func(*firmware.Image) error
}

// openTarget reads the image to write and its payload. Without a reference
// only a factory image is taken.
func openTarget(target, reference string) (*firmware.Image, []byte, string, error) {
	if reference == "" {
		img, err := firmware.Read(target)
		if err != nil {
			return nil, nil, "", fmt.Errorf("%w; a custom SI image needs --custom with the factory 3.6.0.5 UFW", err)
		}

		if img.Target != firmware.SI || firmware.SIVersion(img) == 0 {
			return nil, nil, "", errors.New("the target is not a factory SI image")
		}

		payload, err := firmware.SIPayload(img)

		return img, payload, "", err
	}

	ref, err := firmware.Read(reference)
	if err != nil {
		return nil, nil, "", fmt.Errorf("--custom: %w", err)
	}

	img, err := firmware.ReadSICustom(target, ref)
	if err != nil {
		return nil, nil, "", err
	}

	payload, err := firmware.SICustomPayload(img, ref)

	return img, payload, fmt.Sprintf("custom %x", img.Digest[:4]), err
}

// FlashOpen writes an SI image to a chip that is already in BR23 mode. It
// saves the whole flash first, whatever it holds, asks for confirmation,
// writes and verifies like Update. The chip stays in BR23 mode afterwards.
func FlashOpen(ctx context.Context, opts OpenOptions) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return errors.New("SI updates need Linux or Windows (experimental)")
	}

	if opts.Location == "" || opts.Loader == "" || opts.Target == "" || opts.Backup == "" {
		return errors.New("flash-si-open needs the USB port, the loader, the image and a new backup path")
	}

	loader, err := os.ReadFile(opts.Loader)
	if err != nil {
		return err
	}

	if err = verifyOpenLoader(loader); err != nil {
		return err
	}

	target, payload, name, err := openTarget(opts.Target, opts.Reference)
	if err != nil {
		return err
	}

	if err = preflightEntry(); err != nil {
		return err
	}

	if err = device.EnsureIdle(); err != nil {
		return err
	}

	dest, err := prepareBackupDestination(opts.Backup)
	if err != nil {
		return err
	}
	defer dest.close()

	job := flashJob{
		loader:     loader,
		target:     target,
		payload:    payload,
		save:       dest.save,
		confirm:    opts.Confirm,
		dev:        true,
		targetName: name,
	}

	return finishOpen(job.run(ctx, opts.Location, withDevice, retryablePrewriteRead), opts.Location)
}

// finishOpen says what state the chip was left in. Nothing restarts it here:
// after a developer write the next step is the developer's.
func finishOpen(err error, location string) error {
	var refusal *preWriteRefusal

	switch {
	case err == nil:
		fmt.Fprintf(
			messages,
			"The SI chip is still in BR23 mode. Start the new firmware with: reset-si-open-loader %s\n",
			location,
		)

		return nil
	case errors.Is(err, errAlreadyFactory):
		fmt.Fprintln(messages, "The flash already holds this image. Nothing was written; the SI chip is still in BR23 mode.")

		return nil
	case errors.As(err, &refusal):
		return fmt.Errorf("%w; nothing was written to flash; the SI chip is still in BR23 mode", err)
	}

	return err
}

// EnterLoader switches the SI chip of the wired controller to BR23 mode and
// leaves it there, for the commands that work on an open loader. It writes
// nothing to the flash.
func EnterLoader(ctx context.Context, currentAllowed bool) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return errors.New("SI updates need Linux or Windows (experimental)")
	}

	if err := preflightEntry(); err != nil {
		return err
	}

	return enterLoader(ctx, currentAllowed, realController, enterBR23ForBackup)
}

func enterLoader(
	ctx context.Context,
	currentAllowed bool,
	ops controllerOps,
	enter func(context.Context, *device.Session, device.Identity) error,
) error {
	ctrl, err := identifyController(ctx, ops)
	if err != nil {
		return err
	}
	defer ctrl.close()

	if err = validateBackupIdentity(ctrl.at, ctrl.id); err != nil {
		return err
	}

	if ctrl.id.Main == mainCurrent && !currentAllowed {
		return errors.New("entering BR23 mode from Main 7.2.2.8 was tested with the custom preview firmware only; pass --current-main to allow it")
	}

	if !ctrl.stillAttached() {
		return errors.New("the controller was reconnected before the switch to BR23 mode")
	}

	if err = ctx.Err(); err != nil {
		return err
	}

	fmt.Fprintf(messages, "Controller identified at %s. Switching the SI chip to BR23 mode.\n", ctrl.at.Location)

	if err = enter(ctx, ctrl.session, ctrl.id); err != nil {
		return fmt.Errorf(
			"the switch to BR23 mode failed; nothing was written to flash; check what is on the port before retrying: %w",
			err,
		)
	}

	fmt.Fprintf(
		messages,
		"The SI chip is in BR23 mode at %s and stays there. Nothing was written. "+
			"flash-si-open and dump-si-open start the loader; after one of them reset-si-open-loader restarts the firmware.\n",
		ctrl.at.Location,
	)

	return nil
}
