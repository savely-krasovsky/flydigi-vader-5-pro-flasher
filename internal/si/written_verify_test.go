package si

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestWrittenExpectedStock(t *testing.T) {
	before3605, _ := compatTestPayload(t)
	before3518 := legacyMockFlash(stock3518Payload(t))

	t.Run("upgrade", func(t *testing.T) {
		checkWrittenStock(t, before3518, testkit.Stock(t, "si_chip_V3605.ufw"))
	})
	t.Run("rollback", func(t *testing.T) {
		checkWrittenStock(t, before3605, getFixture3518(t))
	})
}

func checkWrittenStock(t *testing.T, before []byte, path string) {
	t.Helper()

	target, err := firmware.Read(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	hash := fmt.Sprintf("%x", sha256.Sum256(before))

	want, err := expectedWrittenStock(target, before, hash)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	prefix, err := firmware.SIPayload(target)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !bytes.Equal(want[:firmware.SIFlashSize], prefix) || !bytes.Equal(want[firmware.SIFlashSize:], before[firmware.SIFlashSize:]) {
		t.Fatal("wrong expected bytes")
	}

	if verifiedStockSourceForTarget(want, firmware.SIVersion(target)) || verifiedStockSourceForTarget(before, 0x3517) {
		t.Fatal("same-version update or source-only target accepted")
	}

	if _, err = expectedWrittenStock(target, before, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong hash accepted")
	}

	before[0] ^= 1
	if _, err = expectedWrittenStock(target, before, fmt.Sprintf("%x", sha256.Sum256(before))); err == nil {
		t.Fatal("nonstock backup accepted")
	}
}

func TestWrittenReadOnlyVerification(t *testing.T) {
	expected := make([]byte, physicalFlashSize)
	for i := range expected {
		expected[i] = byte(i * 7)
	}

	transient := errors.New("simulated Win31")
	for _, tc := range []struct {
		name                                            string
		transient, again, mismatch, wrongLoader, detach bool
		ok                                              bool
		reads                                           int
	}{
		{name: "verified", ok: true, reads: 2048},
		{name: "read retry", transient: true, ok: true, reads: 2049},
		{name: "repeat failure", transient: true, again: true, reads: 2},
		{name: "tail differs", mismatch: true, reads: 2048},
		{name: "wrong loader", wrongLoader: true},
		{name: "detach", transient: true, detach: true, reads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newFakeLoader(t, expected)
			l.ReadOnly = true

			if tc.wrongLoader {
				l.ID = 0xcd7213
			}

			l.Before = func(c testkit.SICommand, _ []byte) (bool, error) {
				if c.Op == 0xfd05 && tc.transient && (l.Reads == 1 || (tc.again && l.Reads == 2)) {
					return true, transient
				}

				return false, nil
			}
			l.After = func(c testkit.SICommand, b []byte) error {
				if c.Op == 0xfd05 && tc.mismatch && c.Addr == physicalFlashSize-256 {
					b[0] ^= 1
				}

				return nil
			}

			attached := fakeAccess(l, nil, func() error {
				if tc.detach && l.Reads > 0 {
					return errors.New("attachment lost")
				}

				return nil
			})
			access := func(ctx context.Context, location string, action deviceAction) error {
				if location != "original" {
					t.Fatal("wrong port")
				}

				return attached(ctx, location, action)
			}

			err := verifyWrittenWith(context.Background(), "original", expected, access, func(err error) bool { return errors.Is(err, transient) })
			if (err == nil) != tc.ok || l.Reads != tc.reads {
				t.Fatal(err, l.Reads)
			}
		})
	}
}
