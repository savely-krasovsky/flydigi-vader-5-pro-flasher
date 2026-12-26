package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func TestProbeOnlyQueriesInformation(t *testing.T) {
	for kind, want := range map[firmware.Target]string{firmware.RF: "1.0.4.8", firmware.Dongle: "0.4.8.5"} {
		s, cfg, ota := probeSession(kind)

		id, err := probe(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}

		if firmware.FormatVersion(id.version) != want || firmware.FormatVersion(id.main) != "7.2.2.8" || id.crc != 0x9f98dadc || id.uid[12] != 11 {
			t.Fatal("invalid identity")
		}

		info := report{5, 1}
		if len(cfg.Writes) != 2 || !bytes.Equal(cfg.Writes[0], testkit.ConfigRequest(1, 2, 0, 3)) ||
			!bytes.Equal(cfg.Writes[1], testkit.ConfigRequest(4, 2, 0, 6)) ||
			len(ota.Writes) != 1 || !bytes.Equal(ota.Writes[0], info[:]) {
			t.Fatal("unexpected device command")
		}
	}
}

func TestProbeFactorySets(t *testing.T) {
	for _, tc := range []struct {
		name          string
		kind          firmware.Target
		main, version uint16
		mode          byte
	}{
		{"legacy wired", firmware.RF, 0x7154, 0x1026, 1},
		{"legacy receiver", firmware.Dongle, 0x7154, 0x0467, 2},
		{"7.1.4.4 wired", firmware.RF, 0x7144, 0x1026, 1},
		{"7.1.4.4 receiver", firmware.Dongle, 0x7144, 0x0467, 2},
		{"current wired", firmware.RF, 0x7228, 0x1048, 0},
		{"current receiver", firmware.Dongle, 0x7228, 0x0485, 1},
		// The documented transition updates RF before Main.
		{"legacy Main with updated RF", firmware.RF, 0x7154, 0x1048, 1},
		{"7.2.2.6 wired", firmware.RF, 0x7226, 0x1043, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := probeFixture(tc.kind, tc.main, tc.version, tc.mode)

			id, err := probe(t.Context(), s)
			if err != nil {
				t.Fatal(err)
			}

			if id.main != tc.main || id.version != tc.version {
				t.Fatalf("got Main %s, %s %s", firmware.FormatVersion(id.main), tc.kind, firmware.FormatVersion(id.version))
			}
		})
	}

	for _, tc := range []struct {
		name          string
		kind          firmware.Target
		main, version uint16
		mode          byte
	}{
		{"legacy wired with current mode", firmware.RF, 0x7154, 0x1026, 0},
		{"legacy receiver with current mode", firmware.Dongle, 0x7154, 0x0467, 1},
		{"current wired with legacy mode", firmware.RF, 0x7228, 0x1048, 1},
		{"current receiver with legacy mode", firmware.Dongle, 0x7228, 0x0485, 2},
		{"wired with injected mode", firmware.RF, 0x7154, 0x1026, 2},
		{"receiver with cable mode", firmware.Dongle, 0x7154, 0x0467, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := probeFixture(tc.kind, tc.main, tc.version, tc.mode)

			if _, err := probe(t.Context(), s); err == nil {
				t.Fatal("accepted undocumented connection mode")
			}
		})
	}
}

func TestProbeDongleChecksumStrict(t *testing.T) {
	// The old receiver's version is 0x04 0x67. A checksum that omits those
	// substituted version bytes differs by their sum; any other difference fails.
	s, cfg, _ := probeFixture(firmware.Dongle, 0x7154, 0x0467, 2)
	h := cfg.Replies[1][1:]
	h[31] = testkit.Checksum(h[2:31]) - (0x04 + 0x67) - 1
	cfg.Replies[1] = append([]byte{0}, h...)

	if _, err := probe(t.Context(), s); err == nil {
		t.Fatal("accepted a receiver reply with an invalid checksum")
	}
}

func TestProbeRejectsWrongDevice(t *testing.T) {
	for name, edit := range map[string]func(*session, *testkit.Port, *testkit.Port){
		"transport": func(s *session, _, _ *testkit.Port) { s.kind = firmware.RF },
		"type":      func(_ *session, c, _ *testkit.Port) { c.Replies[1] = testkit.Reply(1, 129, 1) },
		"checksum":  func(_ *session, c, _ *testkit.Port) { c.Replies[1][32] ^= 1 },
		"uid":       func(_ *session, c, _ *testkit.Port) { c.Replies[2] = testkit.Reply(4, 0x14, 0x20) },
		"vendor":    func(_ *session, _, p *testkit.Port) { p.Replies[0][4] = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			s, c, p := probeSession(firmware.Dongle)
			edit(s, c, p)

			if _, err := probe(t.Context(), s); err == nil {
				t.Fatal("invalid identity accepted")
			}
		})
	}
}

func TestTargetProtocol(t *testing.T) {
	for _, kind := range []firmware.Target{firmware.RF, firmware.Dongle} {
		img, err := firmware.Parse(testkit.TelinkImage(string(kind), 516))
		if err != nil {
			t.Fatal(err)
		}

		stream := reports(img.Data)

		for _, endEcho := range []bool{true, false} {
			cfg := &testkit.Port{Replies: [][]byte{testkit.Reply(0x1f, 0)}}
			ota := testkit.Echo(stream, endEcho)

			s := session{attachment: attachment{kind: kind}, config: cfg, ota: ota}
			if err := s.program(t.Context(), img, io.Discard, false); err != nil {
				t.Fatal(err)
			}

			if kind == firmware.RF && (len(cfg.Writes) != 1 || !bytes.Equal(cfg.Writes[0], testkit.ConfigRequest(0x1f, 3, 1, 0x23))) {
				t.Fatal("expected exactly one RF request")
			}

			if kind == firmware.Dongle && len(cfg.Writes) != 0 {
				t.Fatal("unexpected controller mode request")
			}

			if len(ota.Writes) != len(stream) || len(ota.Replies) != 0 {
				t.Fatal("incomplete transfer")
			}

			for i, w := range ota.Writes {
				if !bytes.Equal(w, stream[i][:]) {
					t.Fatalf("wrong report %d", i)
				}
			}
		}
	}
}

func TestNoStartOnRejectedMode(t *testing.T) {
	img, err := firmware.Parse(testkit.TelinkImage(string(firmware.RF), 516))
	if err != nil {
		t.Fatal(err)
	}

	for _, r := range [][][]byte{nil, {testkit.Reply(0x1f, 1)}, {testkit.Reply(0x1f, 2)}, {testkit.Reply(0x1f, 0, 1)}} {
		c, p := &testkit.Port{Replies: r}, new(testkit.Port)

		s := session{attachment: attachment{kind: firmware.RF}, config: c, ota: p}
		if s.program(t.Context(), img, io.Discard, false) == nil || len(c.Writes) != 1 || len(p.Writes) > 0 {
			t.Fatal("RF mode rejection was not terminal")
		}
	}

	s, c, p := probeSession(firmware.Dongle)
	if s.program(t.Context(), img, io.Discard, false) == nil || len(c.Writes)+len(p.Writes) != 0 {
		t.Fatal("RF image sent to receiver")
	}
}

func TestRequestModeAckFormats(t *testing.T) {
	badChecksum := testkit.LegacyModeEcho(1)
	badChecksum[31] ^= 1

	wrongLength := testkit.LegacyModeEcho(1)
	wrongLength[3] = 4
	wrongLength[31] = testkit.Checksum(wrongLength[2:31])

	extraPayload := testkit.LegacyModeEcho(1)
	extraPayload[5] = 1
	extraPayload[31] = testkit.Checksum(extraPayload[2:31])

	for _, tc := range []struct {
		name         string
		component    byte
		reply        []byte
		legacy       bool
		allowMissing bool
		acked        bool
		failure      string
	}{
		{"modern success", 1, testkit.Reply(0x1f, 0), false, false, true, ""},
		{"modern rejection", 1, testkit.Reply(0x1f, 1), false, false, false, "rejected (status 1)"},
		{"legacy RF echo", 1, testkit.LegacyModeEcho(1), true, false, true, ""},
		{"legacy Main echo", 0, testkit.LegacyModeEcho(0), true, true, true, ""},
		{"modern rejects echo", 1, testkit.LegacyModeEcho(1), false, false, false, "invalid response"},
		{"wrong echo component", 1, testkit.LegacyModeEcho(0), true, false, false, "invalid response"},
		{"wrong echo length", 1, wrongLength, true, false, false, "invalid response"},
		{"extra echo payload", 1, extraPayload, true, false, false, "invalid response"},
		{"echo bad checksum", 1, badChecksum, true, false, false, "invalid response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &testkit.Port{Replies: [][]byte{tc.reply}}
			acked, err := requestModeWith(t.Context(), d, tc.component, tc.legacy, tc.allowMissing)

			if tc.failure == "" {
				if err != nil || !acked {
					t.Fatalf("acked=%t, err=%v", acked, err)
				}

				return
			}

			if acked || err == nil || !strings.Contains(err.Error(), tc.failure) {
				t.Fatalf("acked=%t, err=%v", acked, err)
			}
		})
	}
}

func TestLegacyRFEchoAck(t *testing.T) {
	img, err := firmware.Parse(testkit.TelinkImage(string(firmware.RF), 516))
	if err != nil {
		t.Fatal(err)
	}

	stream := reports(img.Data)
	bad := testkit.LegacyModeEcho(1)
	bad[31] ^= 1

	for _, tc := range []struct {
		name   string
		legacy bool
		reply  []byte
		ok     bool
	}{
		{"legacy echo", true, testkit.LegacyModeEcho(1), true},
		{"modern rejects echo", false, testkit.LegacyModeEcho(1), false},
		{"wrong echo component", true, testkit.LegacyModeEcho(0), false},
		{"echo bad checksum", true, bad, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &testkit.Port{Replies: [][]byte{tc.reply}}
			ota := testkit.Echo(stream, false)
			s := session{attachment: attachment{kind: firmware.RF}, config: cfg, ota: ota}

			err := s.program(t.Context(), img, io.Discard, tc.legacy)
			if !tc.ok {
				if err == nil || len(ota.Writes) != 0 {
					t.Fatalf("err=%v, transfers=%d", err, len(ota.Writes))
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if len(cfg.Writes) != 1 || !bytes.Equal(cfg.Writes[0], testkit.ConfigRequest(0x1f, 3, 1, 0x23)) {
				t.Fatal("unexpected RF mode request")
			}

			if len(ota.Writes) != len(stream) {
				t.Fatalf("transferred %d of %d reports", len(ota.Writes), len(stream))
			}
		})
	}
}

func TestLegacyReceiverInfoChecksum(t *testing.T) {
	for _, main := range []uint16{0x7144, 0x7154, 0x7228} {
		mode := byte(1)
		if legacyMain(main) {
			mode = 2
		}

		s, cfg, _ := probeFixture(firmware.Dongle, main, 0x0467, mode)
		h := cfg.Replies[1][1:]
		h[31] -= h[17] + h[18]

		if id, err := probe(t.Context(), s); err != nil || id.version != 0x0467 {
			t.Fatalf("old receiver with %04x: %+v %v", main, id, err)
		}
	}

	for _, kind := range []firmware.Target{firmware.RF, firmware.Dongle} {
		for _, change := range []string{"mode", "version", "extra"} {
			s, cfg, _ := probeFixture(kind, 0x7228, 0x0467, 1)
			h := cfg.Replies[1][1:]
			h[31] -= h[17] + h[18]

			switch change {
			case "mode":
				h[6] = 2
			case "version":
				h[18]++
			case "extra":
				h[20]++
			}

			if _, err := probe(t.Context(), s); err == nil {
				t.Fatalf("accepted corrupted response (%s, %s)", kind, change)
			}
		}
	}
}

func probeSession(kind firmware.Target) (*session, *testkit.Port, *testkit.Port) {
	return probeFixture(kind, 0x7228, map[firmware.Target]uint16{firmware.RF: 0x1048, firmware.Dongle: 0x0485}[kind], map[firmware.Target]byte{firmware.RF: 0, firmware.Dongle: 1}[kind])
}

func probeFixture(kind firmware.Target, main, version uint16, mode byte) (*session, *testkit.Port, *testkit.Port) {
	cfg, ota := testkit.ProbePorts(string(kind), main, version, mode)

	return &session{attachment: attachment{kind: kind}, config: cfg, ota: ota}, cfg, ota
}
