// Command siembed prepares the local inputs for go build -tags siembed.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func main() {
	if err := prepare("siassets", os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func prepare(dir string, paths []string) error {
	if len(paths) == 0 {
		return errors.New("usage: go run ./tools/siembed STOCK.ufw [OTHER.ufw]")
	}

	// Validate every input and check that the shared components match before
	// creating any files. All names come from the packer.
	files := make(map[string][]byte)

	for _, path := range paths {
		img, err := firmware.Read(path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}

		parts, err := firmware.SIComponents(img)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}

		for name, data := range parts {
			if previous, ok := files[name]; ok && !bytes.Equal(previous, data) {
				return fmt.Errorf("different copies of %s in factory images", name)
			}

			files[name] = data
		}
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	for name, data := range files {
		if err := install(filepath.Join(dir, name), data); err != nil {
			return err
		}
	}

	fmt.Printf("Prepared %d SI components in %s for go build -tags siembed\n", len(files), dir)

	return nil
}

func install(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		prev, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		if !bytes.Equal(prev, data) {
			return fmt.Errorf("refusing to overwrite a different component at %s", path)
		}

		return nil
	}

	if err != nil {
		return err
	}

	_, writeErr := f.Write(data)

	return errors.Join(writeErr, f.Close())
}
