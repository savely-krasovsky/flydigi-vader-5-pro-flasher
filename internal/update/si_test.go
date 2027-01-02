package update

import (
	"bytes"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestSIDryRunAndGenericWriteRefused(t *testing.T) {
	img := &firmware.Image{Target: firmware.SI, Digest: testkit.SIDigest(0x3605)}

	u := updater{} // Real write must fail even before discovering a device.
	if err := u.run(t.Context(), img, true); err == nil {
		t.Fatal("SI write enabled")
	}

	s, cfg, ota := sessionWith(firmware.RF, 0x7154, 0x1048, 1)
	h := cfg.Replies[1]
	h[20], h[21] = 0x35, 0x18
	h[32] = testkit.Checksum(h[3:32])
	s.Close = func() {}

	var log bytes.Buffer

	u = updater{
		link: device.Link{
			Discover: func() (device.Attachment, error) { return s.Attachment, nil },
			Open:     func(device.Attachment) (*device.Session, error) { return s, nil },
			Probe:    device.Probe,
		},
		out: &log,
	}
	if err := u.run(t.Context(), img, false); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(log.String(), "Nothing written: dry run") || len(cfg.Writes) != 2 || len(ota.Writes) != 1 {
		t.Fatalf("dry run wrote more than identity queries: %s", log.String())
	}

	u.link.Discover = func() (device.Attachment, error) { return device.Attachment{Kind: firmware.Dongle}, nil }
	if err := u.run(t.Context(), img, false); err == nil {
		t.Fatal("receiver accepted for SI")
	}
}

func TestSIDryRunChecksTheController(t *testing.T) {
	for _, tc := range []struct {
		name            string
		main, rfVersion uint16
		ok              bool
	}{
		{"legacy Main", 0x7154, 0x1048, true},
		{"current Main", 0x7228, 0x1048, true},
		{"old radio", 0x7154, 0x1024, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := byte(1)
			if tc.main == 0x7228 {
				mode = 0
			}

			s, cfg, ota := sessionWith(firmware.RF, tc.main, tc.rfVersion, mode)
			s.Close = func() {}

			var log bytes.Buffer

			u := updater{
				link: device.Link{
					Discover: func() (device.Attachment, error) { return s.Attachment, nil },
					Open:     func(device.Attachment) (*device.Session, error) { return s, nil },
					Probe:    device.Probe,
				},
				out:           &log,
				prepareLoader: func(device.Attachment) (mainloader.Waiter, error) { t.Fatal("dry-run tried loader"); return nil, nil },
				confirm:       func(*firmware.Image) error { t.Fatal("dry-run tried confirmation"); return nil },
			}

			err := u.run(t.Context(), &firmware.Image{Target: firmware.SI}, false)
			if (err == nil) != tc.ok || len(cfg.Writes) != 2 || len(ota.Writes) != 1 {
				t.Fatalf("err=%v config=%d ota=%d log=%s", err, len(cfg.Writes), len(ota.Writes), log.String())
			}
		})
	}
}
