//go:build siembed

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/cli"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestEmbeddedSIComponents(t *testing.T) {
	files, err := embeddedSIComponents()
	if err != nil {
		t.Fatal(err)
	}

	if len(files) != 7 && len(files) != 10 {
		t.Fatalf("expected one or two versions with four shared files, got %d files", len(files))
	}

	for _, version := range []string{"3518", "3605"} {
		if len(files[version+"-boot.bin"]) == 0 {
			continue
		}

		t.Run(version, func(t *testing.T) {
			stock, app := testkit.Stock(t, "si_chip_V"+version+".ufw"), os.Getenv("VADER5_SI_APP_"+version)
			if app == "" {
				t.Skip("requires the original application")
			}

			// The embedded components rebuild the original image.
			want, err := os.ReadFile(stock)
			if err != nil {
				t.Fatal(err)
			}

			output := filepath.Join(t.TempDir(), "out.ufw")

			build := cli.Build{SIComponents: embeddedSIComponents}
			if err := cli.Run(t.Context(), []string{"flasher", "si", "pack", app, output}, build); err != nil {
				t.Fatal(err)
			}

			if got, err := os.ReadFile(output); err != nil || !bytes.Equal(got, want) {
				t.Fatal("repacked UFW differs from the original", err)
			}
		})
	}
}
