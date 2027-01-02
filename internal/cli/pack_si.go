package cli

import (
	"errors"
	"os"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

// siComponents takes the vendor parts of an SI image from the template, or
// the built-in ones without a template.
func siComponents(path string, builtIn func() (map[string][]byte, error)) (map[string][]byte, error) {
	if path == "" {
		return builtIn()
	}

	img, err := firmware.Read(path)
	if err != nil {
		return nil, err
	}

	return firmware.SIComponents(img)
}

func packSI(app, output, template string, builtIn func() (map[string][]byte, error)) error {
	files, err := siComponents(template, builtIn)
	if err != nil {
		return err
	}

	img, err := firmware.PackSI(app, files)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	_, writeErr := f.Write(img.Data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}

	out.Done(out.Stdout, "factory SI %s, %d bytes, SHA-256 %x.", firmware.FormatVersion(firmware.SIVersion(img)), len(img.Data), img.Digest)

	return nil
}
