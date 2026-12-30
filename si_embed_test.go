//go:build siembed

package main

import (
	"os"
	"testing"
)

func TestEmbeddedSIComponents(t *testing.T) {
	files, err := siComponents("")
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
			stock, app := os.Getenv("VADER5_SI_"+version), os.Getenv("VADER5_SI_APP_"+version)
			if stock == "" || app == "" {
				t.Skip("requires stock UFW and original application")
			}

			checkPackSIFile(t, app, "", stock)
		})
	}
}
