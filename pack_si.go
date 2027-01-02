package main

import (
	"errors"
	"os"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

func siComponents(path string) (map[string][]byte, error) {
	if path == "" {
		return embeddedSIComponents()
	}

	img, err := firmware.Read(path)
	if err != nil {
		return nil, err
	}

	return firmware.SIComponents(img)
}

func packSI(app, output, template string) error {
	files, err := siComponents(template)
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
