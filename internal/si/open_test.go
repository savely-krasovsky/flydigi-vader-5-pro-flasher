package si

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

// customFixture packs an application that is not a factory one and returns
// the paths of the factory UFW and of the custom one.
func customFixture(t *testing.T) (stock, custom string) {
	t.Helper()

	stock = testkit.Stock(t, "si_chip_V3605.ufw")

	img, err := firmware.Read(stock)
	if err != nil {
		t.Fatal(err)
	}

	files, err := firmware.SIComponents(img)
	if err != nil {
		t.Fatal(err)
	}

	app := filepath.Join(t.TempDir(), "si.bin")
	if err = os.WriteFile(app, bytes.Repeat([]byte{0x5a, 0x11, 0xc3}, 60000), 0o600); err != nil {
		t.Fatal(err)
	}

	packed, err := firmware.PackSICustom(app, files)
	if err != nil {
		t.Fatal(err)
	}

	custom = filepath.Join(t.TempDir(), "custom.ufw")
	if err = os.WriteFile(custom, packed.Data, 0o600); err != nil {
		t.Fatal(err)
	}

	return stock, custom
}

func TestOpenTarget(t *testing.T) {
	stock, custom := customFixture(t)

	img, payload, name, err := openTarget(stock, "")
	if err != nil || name != "" || firmware.SIVersion(img) != firmware.SI3605 || len(payload) != firmware.SIFlashSize {
		t.Fatal("factory target", err, name)
	}

	if _, _, _, err = openTarget(custom, ""); err == nil || !strings.Contains(err.Error(), "--custom") {
		t.Fatal("a custom image was taken without --custom:", err)
	}

	img, other, name, err := openTarget(custom, stock)
	if err != nil || !strings.HasPrefix(name, "custom ") || firmware.SIVersion(img) != 0 || bytes.Equal(other, payload) {
		t.Fatal("custom target", err, name)
	}

	if _, _, _, err = openTarget(stock, stock); err == nil {
		t.Fatal("the factory image passed as a custom one")
	}

	if _, _, _, err = openTarget(custom, testkit.Stock(t, "si_chip_V3518.ufw")); err == nil {
		t.Fatal("3.5.1.8 was taken as the reference")
	}

	if _, _, _, err = openTarget(custom, custom); err == nil {
		t.Fatal("a custom image was taken as its own reference")
	}
}

// openWrite runs a developer write over initial on the fake loader.
func openWrite(t *testing.T, initial []byte, target, reference string, confirm error) (*testkit.SILoader, []byte, error) {
	t.Helper()

	img, payload, name, err := openTarget(target, reference)
	if err != nil {
		t.Fatal(err)
	}

	blob := readFixtureBlob(t, getFixtureLoader(t))
	l := newFakeLoader(t, bytes.Clone(initial))
	l.Blob = blob

	var saved []byte

	job := flashJob{
		loader: blob, target: img, payload: payload, dev: true, targetName: name,
		save:    func(b []byte) error { saved = bytes.Clone(b); return nil },
		confirm: func(*firmware.Image) error { return confirm },
	}

	err = job.run(context.Background(), "mock", fakeAccess(l, nil, nil), retryablePrewriteRead)
	if !bytes.Equal(saved, initial) || l.Armed {
		t.Fatalf("backup=%t armed=%t", bytes.Equal(saved, initial), l.Armed)
	}

	if !bytes.Equal(l.Flash[firmware.SIFlashSize:], initial[firmware.SIFlashSize:]) {
		t.Fatal("the settings area changed")
	}

	return l, payload, err
}

func TestOpenWrite(t *testing.T) {
	stock, custom := customFixture(t)

	// An installed firmware that no list knows, as a failed experiment leaves it.
	unknown := legacyMockFlash(bytes.Repeat([]byte{0xa7, 0x3c}, firmware.SIFlashSize/2))

	l, customPayload, err := openWrite(t, unknown, custom, stock, nil)
	if err != nil || l.Writes == 0 || !bytes.Equal(l.Flash[:firmware.SIFlashSize], customPayload) {
		t.Fatal("custom image over unknown contents:", err)
	}

	if err = finishOpen(err, "port"); err != nil {
		t.Fatal(err)
	}

	// The way back: the factory image over the custom one.
	withCustom := bytes.Clone(l.Flash)

	l, stockPayload, err := openWrite(t, withCustom, stock, "", nil)
	if err != nil || l.Writes == 0 || !bytes.Equal(l.Flash[:firmware.SIFlashSize], stockPayload) {
		t.Fatal("factory image over the custom one:", err)
	}

	if !verifiedSourceFlash(l.Flash, firmware.SI3605) {
		t.Fatal("the restored flash is not factory 3.6.0.5")
	}

	// Writing what is already there is not a write.
	l, _, err = openWrite(t, bytes.Clone(l.Flash), stock, "", nil)
	if l.Writes != 0 || !errors.Is(err, errAlreadyFactory) || finishOpen(err, "port") != nil {
		t.Fatal("the same image was written again:", err, l.Writes)
	}

	// A refused confirmation leaves the flash alone and says where the chip is.
	l, _, err = openWrite(t, withCustom, stock, "", errors.New("cancelled"))
	if l.Writes != 0 || err == nil || !bytes.Equal(l.Flash, withCustom) {
		t.Fatal("a refused confirmation wrote:", err, l.Writes)
	}

	if err = finishOpen(err, "port"); err == nil || !strings.Contains(err.Error(), "still in BR23 mode") {
		t.Fatal("the refusal does not say where the chip was left:", err)
	}
}

func TestOpenJobKeepsTheGates(t *testing.T) {
	stock, _ := customFixture(t)

	img, payload, _, err := openTarget(stock, "")
	if err != nil {
		t.Fatal(err)
	}

	// Without dev the same job refuses a source it does not know.
	blob := readFixtureBlob(t, getFixtureLoader(t))
	l := newFakeLoader(t, legacyMockFlash(bytes.Repeat([]byte{0xa7, 0x3c}, firmware.SIFlashSize/2)))
	l.Blob = blob

	job := flashJob{
		sourceVersion: firmware.SI3518, loader: blob, target: img, payload: payload,
		save:    func([]byte) error { return nil },
		confirm: func(*firmware.Image) error { t.Fatal("asked to confirm"); return nil },
	}

	err = job.run(context.Background(), "mock", fakeAccess(l, nil, nil), retryablePrewriteRead)
	if err == nil || l.Writes != 0 {
		t.Fatal("an unknown source was written without developer mode:", err)
	}
}

func TestEnterLoader(t *testing.T) {
	at := device.Attachment{Kind: firmware.RF, Location: "port"}

	for _, tc := range []struct {
		name    string
		id      device.Identity
		current bool
		moved   bool
		fail    error
		entered bool
	}{
		{name: "legacy Main", id: device.Identity{Main: 0x7154, SI: 0x3605, Version: 0x1048}, entered: true},
		{name: "current Main needs the flag", id: device.Identity{Main: 0x7228, SI: 0x3605, Version: 0x1048}},
		{name: "current Main", id: device.Identity{Main: 0x7228, SI: 0x3605, Version: 0x1048}, current: true, entered: true},
		{name: "unknown SI", id: device.Identity{Main: 0x7228, SI: 0x3700, Version: 0x1048}, current: true},
		{name: "old RF", id: device.Identity{Main: 0x7154, SI: 0x3605, Version: 0x1026}},
		{name: "reconnected", id: device.Identity{Main: 0x7154, SI: 0x3605, Version: 0x1048}, moved: true},
		{name: "entry fails", id: device.Identity{Main: 0x7154, SI: 0x3605, Version: 0x1048}, fail: errors.New("no disk"), entered: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			discovered, closed, unlocked, entered := 0, false, false, false

			ops := controllerOps{
				idle: func() error { return nil },
				lock: func() (func(), error) { return func() { unlocked = true }, nil },
				discover: func() (device.Attachment, error) {
					discovered++
					if tc.moved && discovered > 1 {
						return device.Attachment{Kind: firmware.RF, Location: "other"}, nil
					}

					return at, nil
				},
				open: func(device.Attachment) (*device.Session, error) {
					return &device.Session{Close: func() { closed = true }}, nil
				},
				probe: func(context.Context, *device.Session) (device.Identity, error) { return tc.id, nil },
			}

			err := enterLoader(context.Background(), tc.current, ops, func(_ context.Context, _ *device.Session, id device.Identity) error {
				entered = true

				if id != tc.id {
					t.Fatal("wrong identity")
				}

				return tc.fail
			})

			if entered != tc.entered || (err == nil) != (tc.entered && tc.fail == nil) || !closed || !unlocked {
				t.Fatalf("entered=%t err=%v closed=%t unlocked=%t", entered, err, closed, unlocked)
			}
		})
	}
}
