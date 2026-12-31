package si

import (
	"bytes"
	"crypto/sha256"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
	"os"
	"testing"
)

func TestSourceDigestFromFactory(t *testing.T) {
	p := testkit.Stock(t, "si_chip_V3518.ufw")
	if err := validateOptionalSource(p, 0x3518); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSourceDigestFromReadback(t *testing.T) {
	p, dump := testkit.Stock(t, "si_chip_V3518.ufw"), os.Getenv("VADER5_NATIVE_SI_3518")
	if dump == "" {
		t.Skip("physical readback required")
	}

	im, err := firmware.Read(p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	b, err := firmware.SIPayload(im)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(d) != physicalFlashSize || !bytes.Equal(b, d[:firmware.SIFlashSize]) {
		t.Fatal("stock differs from physical source readback")
	}

	if !verifiedSourceFlash(d, 0x3518) {
		t.Fatalf("stock hash mismatch: %x", sha256.Sum256(b))
	}

	d[0] ^= 1
	if verifiedSourceFlash(d, 0x3518) {
		t.Fatal("modified source accepted")
	}

	d[0] ^= 1

	d[firmware.SIFlashSize] ^= 1
	if !verifiedSourceFlash(d, 0x3518) {
		t.Fatal("protected tail must not influence stock payload validation")
	}
}

func TestOptionalSourceValidation(t *testing.T) {
	if err := validateOptionalSource("", 0x3518); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if verifiedSourceFlash(nil, 0x3518) || verifiedSourceFlash(make([]byte, physicalFlashSize), 0x3605) {
		t.Fatal("non-stock accepted")
	}
}

func TestReverseStockDigest(t *testing.T) {
	p := testkit.Stock(t, "si_chip_V3605.ufw")

	im, err := firmware.Read(p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	b, err := firmware.SIPayload(im)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := make([]byte, physicalFlashSize)
	copy(d, b)

	if !verifiedSourceFlash(d, 0x3605) || verifiedSourceFlash(d, 0x3518) {
		t.Fatal("reverse reference mismatch")
	}

	if err := validateOptionalSource(p, 0x3605); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if validateOptionalSource(p, 0x3518) == nil {
		t.Fatal("wrong optional source accepted")
	}

	d[15] ^= 1
	if verifiedSourceFlash(d, 0x3605) {
		t.Fatal("corrupt source accepted")
	}
}
