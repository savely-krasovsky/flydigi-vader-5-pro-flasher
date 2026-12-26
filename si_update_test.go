package main

import (
	"bytes"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestSISwitchFrame(t *testing.T) {
	b := siSwitchFrame()

	want := make([]byte, 33)
	copy(want, []byte{0, 0x5a, 0xa5, 0x1f, 3, 2, 0x24})

	if !bytes.Equal(b, want) || testkit.Checksum(b[3:6]) != b[6] {
		t.Fatalf("legacy SI SwitchUsb frame incorrect: %x", b)
	}
}
func TestSINormalIdentity(t *testing.T) {
	a := device.Attachment{Kind: firmware.RF, Location: "usb port"}

	id := device.Identity{Main: 0x7154, SI: 0x3518, Version: 0x1048, CRC: 0x1234, UID: [13]byte{0x14, 0x20, 1}}
	if err := validateSINormalIdentity(a, id, 0x3605); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []device.Identity{{Main: 0x7228, SI: 0x3518, Version: 0x1048}, {Main: 0x7154, SI: 0x3517, Version: 0x1048}, {Main: 0x7154, SI: 0x3518, Version: 0x1024}} {
		if validateSINormalIdentity(a, bad, 0x3605) == nil {
			t.Fatal("unverified source accepted")
		}
	}

	post := id

	post.SI = 0x3605
	if err := verifySIReturn(a, a, id, post, 0x3605); err != nil {
		t.Fatal(err)
	}

	post.UID[2]++
	if verifySIReturn(a, a, id, post, 0x3605) == nil {
		t.Fatal("different board accepted")
	}

	post = id
	post.SI = 0x3605
	b := a

	b.Location = "other port"
	if verifySIReturn(a, b, id, post, 0x3605) == nil {
		t.Fatal("different port accepted")
	}

	post.CRC++
	if verifySIReturn(a, a, id, post, 0x3605) == nil {
		t.Fatal("unexpected RF image accepted")
	}
}

func TestReverseReturn(t *testing.T) {
	a := device.Attachment{Kind: firmware.RF, Location: "original"}

	old := device.Identity{Main: 0x7154, SI: 0x3605, Version: 0x1048, CRC: 0x1234}
	if err := validateSINormalIdentity(a, old, 0x3518); err != nil {
		t.Fatal(err)
	}

	post := old

	post.SI = 0x3518
	if err := verifySIReturn(a, a, old, post, 0x3518); err != nil {
		t.Fatal(err)
	}

	if verifySIReturn(a, a, old, old, 0x3518) == nil {
		t.Fatal("unchanged source accepted")
	}

	old.Main = 0x7228
	if validateSINormalIdentity(a, old, 0x3518) == nil {
		t.Fatal("reverse on new Main accepted")
	}
}

func TestSISameVersionSourceIdentity(t *testing.T) {
	a := device.Attachment{Kind: firmware.RF, Location: "mock"}

	id := device.Identity{Main: 0x7154, SI: 0x3605, Version: 0x1048}
	if validateSINormalTransition(a, id, 0x3605, true) != nil || validateSINormalTransition(a, id, 0x3605, false) == nil {
		t.Fatal("same version must be explicit")
	}

	id.SI = 0x3518
	if validateSINormalTransition(a, id, 0x3605, true) == nil || validateSINormalTransition(a, id, 0x3605, false) != nil {
		t.Fatal("ordinary upgrade must remain separate")
	}

	id.SI = 0x3605

	id.Main = 0x7228
	if validateSINormalTransition(a, id, 0x3605, true) == nil {
		t.Fatal("unvalidated modern Main accepted")
	}
}

func siFixtureImage(want uint16) *firmware.Image {
	return &firmware.Image{Target: firmware.SI, Digest: testkit.SIDigest(want)}
}

func TestSITransition(t *testing.T) {
	for _, tc := range []struct {
		main, old, next uint16
		ok              bool
	}{
		{0x7154, 0x3517, 0x3605, false},
		{0x7154, 0x3518, 0x3605, true},
		{0x7154, 0x3605, 0x3605, false},
		{0x7228, 0x3605, 0x3605, false},
		{0x7228, 0x3517, 0x3605, false},
		{0x7154, 0, 0x3605, false},
		{0x7154, 0x3606, 0x3605, false},
		{0x7154, 0x3605, 0x3518, true},
		{0x7228, 0x3605, 0x3518, false},
		{0x7154, 0x3518, 0x3518, false},
	} {
		err := checkSITransition(device.Identity{Main: tc.main, SI: tc.old, Version: 0x1048}, siFixtureImage(tc.next))
		if (err == nil) != tc.ok {
			t.Errorf("%04x / %04x -> %04x: %v", tc.main, tc.old, tc.next, err)
		}
	}
}
