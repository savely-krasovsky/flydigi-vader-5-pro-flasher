package main

import (
	"bytes"
	"testing"
)

func TestSISwitchFrame(t *testing.T) {
	for _, wp := range []bool{false, true} {
		b := siSwitchFrame(wp)

		n := 32
		if wp {
			n = 33
		}

		want := make([]byte, n)
		copy(want, []byte{0, 0x5a, 0xa5, 0x1f, 3, 2, 0x24})

		if !bytes.Equal(b, want) || sum(b[3:6]) != b[6] {
			t.Fatalf("legacy SI SwitchUsb frame incorrect: %x", b)
		}
	}
}
func TestSINormalIdentity(t *testing.T) {
	a := attachment{kind: rf, location: "usb port"}

	id := identity{main: 0x7154, si: 0x3518, version: 0x1048, crc: 0x1234, uid: [13]byte{0x14, 0x20, 1}}
	if err := validateSINormalIdentity(a, id); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []identity{{main: 0x7228, si: 0x3518, version: 0x1048}, {main: 0x7154, si: 0x3517, version: 0x1048}, {main: 0x7154, si: 0x3518, version: 0x1024}} {
		if validateSINormalIdentity(a, bad) == nil {
			t.Fatal("unverified source accepted")
		}
	}

	post := id

	post.si = 0x3605
	if err := verifySIReturn(a, a, id, post); err != nil {
		t.Fatal(err)
	}

	post.uid[2]++
	if verifySIReturn(a, a, id, post) == nil {
		t.Fatal("different board accepted")
	}

	post = id
	post.si = 0x3605
	b := a

	b.location = "other port"
	if verifySIReturn(a, b, id, post) == nil {
		t.Fatal("different port accepted")
	}

	post.crc++
	if verifySIReturn(a, a, id, post) == nil {
		t.Fatal("unexpected RF image accepted")
	}
}
