//go:build siembed

package main

import (
	"os"
	"testing"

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

			checkPackSIFile(t, app, "", stock)
		})
	}
}
