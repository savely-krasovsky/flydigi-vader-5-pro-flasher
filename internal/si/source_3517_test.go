package si

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func legacy3517Fixture(t *testing.T) []byte {
	t.Helper()

	p := os.Getenv("VADER5_NATIVE_SI_3517")
	if p == "" {
		t.Skip("requires local exact 3517 physical evidence")
	}

	raw, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}

	if !verifiedSourceFlash(raw, 0x3517) {
		t.Fatal("unrecognized 3517 fixture")
	}

	f := bytes.Repeat([]byte{0xff}, physicalFlashSize)
	copy(f, raw[:firmware.SIFlashSize])

	for i := firmware.SIFlashSize; i < len(f); i += 83 {
		f[i] = byte(i % 251)
	}

	return f
}

func Test3517SourceGuards(t *testing.T) {
	if !verifiedSourceDigest(physicalSHA256V3517, 0x3517) || verifiedSourceDigest(physicalSHA256V3517, 0x3518) || verifiedSourceDigest(physicalSHA256V3518, 0x3517) || physicalHash(0x3517) != "" {
		t.Fatal("source-only digest separation")
	}

	if validateOptionalSource("", 0x3517) != nil || validateOptionalSource("unverified.ufw", 0x3517) == nil {
		t.Fatal("unverified 3517 source container accepted")
	}

	if verifiedSourceDigest(physicalSHA256V3517[:63]+"0", 0x3517) {
		t.Fatal("mutated digest accepted")
	}

	a := device.Attachment{Location: "mock", Kind: firmware.RF}

	id := device.Identity{Main: 0x7154, SI: 0x3517, Version: 0x1048, UID: [13]byte{1, 2, 3}, CRC: 123}
	if ValidateTransition(a, id, 0x3605, false) != nil || ValidateTransition(a, id, 0x3605, true) == nil || ValidateTransition(a, id, 0x3518, false) == nil || ValidateTransition(a, id, 0x3517, false) == nil {
		t.Fatal("invalid 3517 transition gate")
	}

	post := id

	post.SI = 0x3605
	if verifyReturn(a, a, id, post, 0x3605) != nil {
		t.Fatal("valid 3517 return refused")
	}

	post.UID[1]++
	if verifyReturn(a, a, id, post, 0x3605) == nil {
		t.Fatal("wrong board accepted")
	}
}

func Test3517PhysicalGuardAndExpectedWritten(t *testing.T) {
	f := legacy3517Fixture(t)
	if verifiedSourceFlash(f, 0x3518) || verifiedSourceFlash(f, 0x3605) || verifiedSourceFlash(f[:len(f)-1], 0x3517) {
		t.Fatal("wrong version or geometry")
	}

	for _, i := range []int{0, 0x1000, 0x38fdf} {
		f[i] ^= 1
		if verifiedSourceFlash(f, 0x3517) {
			t.Fatal("modified code accepted")
		}

		f[i] ^= 1
	}

	for i := 0x38fe0; i < firmware.SIFlashSize; i++ {
		f[i] ^= 1
		if verifiedSourceFlash(f, 0x3517) {
			t.Fatal("modified marker accepted")
		}

		f[i] ^= 1
	}

	f[firmware.SIFlashSize] ^= 1
	if !verifiedSourceFlash(f, 0x3517) {
		t.Fatal("private tail mistakenly included in prefix digest")
	}

	p := os.Getenv("VADER5_SI_3605")
	if p == "" {
		t.Skip("needs exact target")
	}

	target, e := firmware.Read(p)
	if e != nil {
		t.Fatal(e)
	}

	got, e := expectedWrittenStock(target, f, fmt.Sprintf("%x", sha256.Sum256(f)))
	if e != nil {
		t.Fatal(e)
	}

	if !bytes.Equal(got[firmware.SIFlashSize:], f[firmware.SIFlashSize:]) {
		t.Fatal("private tail changed")
	}
}

func Test3517ExactMockUpgrade(t *testing.T) {
	runExactLegacyMockUpgrade(t, legacy3517Fixture(t), 0x3517)
}
