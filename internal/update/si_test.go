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
		discover: func() (device.Attachment, error) { return s.Attachment, nil },
		open:     func(device.Attachment) (*device.Session, error) { return s, nil },
		out:      &log,
	}
	if err := u.run(t.Context(), img, false); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(log.String(), "no update mode entered") || len(cfg.Writes) != 2 || len(ota.Writes) != 1 {
		t.Fatalf("dry run wrote more than identity queries: %s", log.String())
	}

	u.discover = func() (device.Attachment, error) { return device.Attachment{Kind: firmware.Dongle}, nil }
	if err := u.run(t.Context(), img, false); err == nil {
		t.Fatal("receiver accepted for SI")
	}
}

func TestSICompatibleDryRun(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		main, rfVersion, old, next uint16
		opt, ok                    bool
	}{
		{"same explicit", 0x7154, 0x1048, 0x3605, 0x3605, true, true},
		{"same implicit", 0x7154, 0x1048, 0x3605, 0x3605, false, false},
		{"downgrade explicit", 0x7154, 0x1048, 0x3605, 0x3518, true, true},
		{"upgrade 3517", 0x7154, 0x1048, 0x3517, 0x3605, false, true},
		{"3517 old RF refused", 0x7154, 0x1024, 0x3517, 0x3605, false, false},
		{"3517 downgrade refused", 0x7154, 0x1048, 0x3517, 0x3518, false, false},
		{"upgrade normal", 0x7154, 0x1048, 0x3518, 0x3605, false, true},
		{"upgrade incompatible flag", 0x7154, 0x1048, 0x3518, 0x3605, true, false},
		{"modern main unvalidated", 0x7228, 0x1048, 0x3605, 0x3605, true, false},
		{"old RF refused", 0x7154, 0x1024, 0x3605, 0x3605, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := byte(1)
			if tc.main == 0x7228 {
				mode = 0
			}

			s, cfg, ota := sessionWith(firmware.RF, tc.main, tc.rfVersion, mode)
			h := cfg.Replies[1]
			h[20], h[21] = byte(tc.old>>8), byte(tc.old)
			h[32] = testkit.Checksum(h[3:32])
			s.Close = func() {}

			var log bytes.Buffer

			u := updater{discover: func() (device.Attachment, error) { return s.Attachment, nil }, open: func(device.Attachment) (*device.Session, error) { return s, nil }, out: &log, siCompatibleLightingSource: tc.opt, prepareLoader: func(device.Attachment) (mainloader.Waiter, error) { t.Fatal("dry-run tried loader"); return nil, nil }, confirm: func(*firmware.Image) error { t.Fatal("dry-run tried confirmation"); return nil }}

			err := u.run(t.Context(), &firmware.Image{Target: firmware.SI, Digest: testkit.SIDigest(tc.next)}, false)
			if (err == nil) != tc.ok || len(cfg.Writes) != 2 || len(ota.Writes) != 1 {
				t.Fatalf("err=%v config=%d ota=%d log=%s", err, len(cfg.Writes), len(ota.Writes), log.String())
			}

			if tc.opt && tc.ok && !strings.Contains(log.String(), "physical payload compatibility NOT checked in dry-run") {
				t.Fatal("missing limitation")
			}
		})
	}

	img := &firmware.Image{Target: firmware.SI, Digest: testkit.SIDigest(0x3605)}
	if err := Run(t.Context(), img, Options{SICompatibleLightingSource: true}); err == nil || !strings.Contains(err.Error(), "reference") {
		t.Fatal("missing exact source reference not refused before discovery", err)
	}
}
