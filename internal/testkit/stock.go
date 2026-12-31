package testkit

import (
	"embed"
	"os"
	"path/filepath"
	"testing"
)

//go:embed testdata/*.bin testdata/*.ufw
var stock embed.FS

// Stock returns the path of a copy of a factory file kept in testdata.
func Stock(t testing.TB, name string) string {
	t.Helper()

	body, err := stock.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}
