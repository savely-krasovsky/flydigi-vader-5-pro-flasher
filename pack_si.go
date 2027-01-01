package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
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

func packSI(o options) error {
	files, err := siComponents(o.source)
	if err != nil {
		return err
	}

	pack := firmware.PackSI
	if o.custom {
		pack = firmware.PackSICustom
	}

	img, err := pack(o.path, files)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(o.output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	_, writeErr := f.Write(img.Data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}

	if o.custom {
		fmt.Printf("Custom SI in the 3.6.0.5 container, %d bytes, SHA-256 %x. Only flash-si-open --custom writes it.\n", len(img.Data), img.Digest)

		return nil
	}

	fmt.Printf("Verified factory SI %s, %d bytes, SHA-256 %x\n", firmware.FormatVersion(firmware.SIVersion(img)), len(img.Data), img.Digest)

	return nil
}
