package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func reply(cmd byte, data ...byte) []byte {
	var p [32]byte
	copy(p[:], []byte{0x5a, 0xa5, cmd, 1, 0})
	copy(p[5:], data)
	p[31] = sum(p[2:31])

	return p[:]
}

func configRequest(cmd, size, component, check byte) []byte {
	var p [33]byte
	copy(p[:], []byte{0, 0x5a, 0xa5, cmd, size, component})
	p[32] = check

	return p[:]
}

// Factory Main 7.1.5.4 leaves the 0x1f request in the reply buffer; the
// dispatcher only recomputes the trailing checksum.
func legacyModeEcho(component byte) []byte {
	var p [32]byte
	copy(p[:], []byte{0x5a, 0xa5, 0x1f, 3, component})
	p[31] = sum(p[2:31])

	return p[:]
}

func probeSession(kind target) (*session, *fakePort, *fakePort) {
	return probeFixture(kind, 0x7228, map[target]uint16{rf: 0x1048, dongle: 0x0485}[kind], map[target]byte{rf: 0, dongle: 1}[kind])
}

func probeFixture(kind target, main, version uint16, mode byte) (*session, *fakePort, *fakePort) {
	h := reply(1, 130)
	h[6] = mode

	if kind == dongle {
		h[12] = 0x40
	}

	copy(h[15:], []byte{byte(main >> 8), byte(main)})

	at := 27
	if kind == dongle {
		at = 17
	}

	copy(h[at:], []byte{byte(version >> 8), byte(version)})
	h[19], h[20] = 0x36, 0x05
	h[31] = sum(h[2:31])
	cfg := &fakePort{replies: [][]byte{
		{0xef, 0, 0}, // ignore concurrent gamepad input
		append([]byte{0}, h...),
		reply(4, 0x14, 0x20, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11),
	}}
	info := report{5, 1, 8, 0, 4, 3, 2, 1, 0xdc, 0xda, 0x98, 0x9f}
	ota := &fakePort{replies: [][]byte{info[:]}}

	return &session{attachment: attachment{kind: kind}, config: cfg, ota: ota}, cfg, ota
}

func TestProbeOnlyQueriesInformation(t *testing.T) {
	for kind, want := range map[target]string{rf: "1.0.4.8", dongle: "0.4.8.5"} {
		s, cfg, ota := probeSession(kind)

		id, err := probe(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}

		if version(id.version) != want || version(id.main) != "7.2.2.8" || id.crc != 0x9f98dadc || id.uid[12] != 11 {
			t.Fatal("invalid identity")
		}

		info := report{5, 1}
		if len(cfg.writes) != 2 || !bytes.Equal(cfg.writes[0], configRequest(1, 2, 0, 3)) ||
			!bytes.Equal(cfg.writes[1], configRequest(4, 2, 0, 6)) ||
			len(ota.writes) != 1 || !bytes.Equal(ota.writes[0], info[:]) {
			t.Fatal("unexpected device command")
		}
	}
}

func TestProbeFactorySets(t *testing.T) {
	for _, tc := range []struct {
		name          string
		kind          target
		main, version uint16
		mode          byte
	}{
		{"legacy wired", rf, 0x7154, 0x1026, 1},
		{"legacy receiver", dongle, 0x7154, 0x0467, 2},
		{"7.1.4.4 wired", rf, 0x7144, 0x1026, 1},
		{"7.1.4.4 receiver", dongle, 0x7144, 0x0467, 2},
		{"current wired", rf, 0x7228, 0x1048, 0},
		{"current receiver", dongle, 0x7228, 0x0485, 1},
		// The documented transition updates RF before Main.
		{"legacy Main with updated RF", rf, 0x7154, 0x1048, 1},
		{"7.2.2.6 wired", rf, 0x7226, 0x1043, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := probeFixture(tc.kind, tc.main, tc.version, tc.mode)

			id, err := probe(t.Context(), s)
			if err != nil {
				t.Fatal(err)
			}

			if id.main != tc.main || id.version != tc.version {
				t.Fatalf("got Main %s, %s %s", version(id.main), tc.kind, version(id.version))
			}
		})
	}

	for _, tc := range []struct {
		name          string
		kind          target
		main, version uint16
		mode          byte
	}{
		{"legacy wired with current mode", rf, 0x7154, 0x1026, 0},
		{"legacy receiver with current mode", dongle, 0x7154, 0x0467, 1},
		{"current wired with legacy mode", rf, 0x7228, 0x1048, 1},
		{"current receiver with legacy mode", dongle, 0x7228, 0x0485, 2},
		{"wired with injected mode", rf, 0x7154, 0x1026, 2},
		{"receiver with cable mode", dongle, 0x7154, 0x0467, 0},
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
	s, cfg, _ := probeFixture(dongle, 0x7154, 0x0467, 2)
	h := cfg.replies[1][1:]
	h[31] = sum(h[2:31]) - (0x04 + 0x67) - 1
	cfg.replies[1] = append([]byte{0}, h...)

	if _, err := probe(t.Context(), s); err == nil {
		t.Fatal("accepted a receiver reply with an invalid checksum")
	}
}

func TestProbeRejectsWrongDevice(t *testing.T) {
	for name, edit := range map[string]func(*session, *fakePort, *fakePort){
		"transport": func(s *session, _, _ *fakePort) { s.kind = rf },
		"type":      func(_ *session, c, _ *fakePort) { c.replies[1] = reply(1, 129, 1) },
		"checksum":  func(_ *session, c, _ *fakePort) { c.replies[1][32] ^= 1 },
		"uid":       func(_ *session, c, _ *fakePort) { c.replies[2] = reply(4, 0x14, 0x20) },
		"vendor":    func(_ *session, _, p *fakePort) { p.replies[0][4] = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			s, c, p := probeSession(dongle)
			edit(s, c, p)

			if _, err := probe(t.Context(), s); err == nil {
				t.Fatal("invalid identity accepted")
			}
		})
	}
}

func TestTargetProtocol(t *testing.T) {
	for _, kind := range []target{rf, dongle} {
		img, err := parseImage(fixture(kind, 516))
		if err != nil {
			t.Fatal(err)
		}

		stream := reports(img.data)

		for _, endEcho := range []bool{true, false} {
			cfg := &fakePort{replies: [][]byte{reply(0x1f, 0)}}
			ota := echo(stream, endEcho)

			s := session{attachment: attachment{kind: kind}, config: cfg, ota: ota}
			if err := s.program(t.Context(), img, io.Discard, false); err != nil {
				t.Fatal(err)
			}

			if kind == rf && (len(cfg.writes) != 1 || !bytes.Equal(cfg.writes[0], configRequest(0x1f, 3, 1, 0x23))) {
				t.Fatal("expected exactly one RF request")
			}

			if kind == dongle && len(cfg.writes) != 0 {
				t.Fatal("unexpected controller mode request")
			}

			if len(ota.writes) != len(stream) || len(ota.replies) != 0 {
				t.Fatal("incomplete transfer")
			}

			for i, w := range ota.writes {
				if !bytes.Equal(w, stream[i][:]) {
					t.Fatalf("wrong report %d", i)
				}
			}
		}
	}
}

func TestNoStartOnRejectedMode(t *testing.T) {
	img, err := parseImage(fixture(rf, 516))
	if err != nil {
		t.Fatal(err)
	}

	for _, r := range [][][]byte{nil, {reply(0x1f, 1)}, {reply(0x1f, 2)}, {reply(0x1f, 0, 1)}} {
		c, p := &fakePort{replies: r}, new(fakePort)

		s := session{attachment: attachment{kind: rf}, config: c, ota: p}
		if s.program(t.Context(), img, io.Discard, false) == nil || len(c.writes) != 1 || len(p.writes) > 0 {
			t.Fatal("RF mode rejection was not terminal")
		}
	}

	s, c, p := probeSession(dongle)
	if s.program(t.Context(), img, io.Discard, false) == nil || len(c.writes)+len(p.writes) != 0 {
		t.Fatal("RF image sent to receiver")
	}
}

func TestRequestModeAckFormats(t *testing.T) {
	badChecksum := legacyModeEcho(1)
	badChecksum[31] ^= 1

	wrongLength := legacyModeEcho(1)
	wrongLength[3] = 4
	wrongLength[31] = sum(wrongLength[2:31])

	extraPayload := legacyModeEcho(1)
	extraPayload[5] = 1
	extraPayload[31] = sum(extraPayload[2:31])

	for _, tc := range []struct {
		name         string
		component    byte
		reply        []byte
		legacy       bool
		allowMissing bool
		acked        bool
		failure      string
	}{
		{"modern success", 1, reply(0x1f, 0), false, false, true, ""},
		{"modern rejection", 1, reply(0x1f, 1), false, false, false, "rejected (status 1)"},
		{"legacy RF echo", 1, legacyModeEcho(1), true, false, true, ""},
		{"legacy Main echo", 0, legacyModeEcho(0), true, true, true, ""},
		{"modern rejects echo", 1, legacyModeEcho(1), false, false, false, "invalid response"},
		{"wrong echo component", 1, legacyModeEcho(0), true, false, false, "invalid response"},
		{"wrong echo length", 1, wrongLength, true, false, false, "invalid response"},
		{"extra echo payload", 1, extraPayload, true, false, false, "invalid response"},
		{"echo bad checksum", 1, badChecksum, true, false, false, "invalid response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &fakePort{replies: [][]byte{tc.reply}}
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
	img, err := parseImage(fixture(rf, 516))
	if err != nil {
		t.Fatal(err)
	}

	stream := reports(img.data)
	bad := legacyModeEcho(1)
	bad[31] ^= 1

	for _, tc := range []struct {
		name   string
		legacy bool
		reply  []byte
		ok     bool
	}{
		{"legacy echo", true, legacyModeEcho(1), true},
		{"modern rejects echo", false, legacyModeEcho(1), false},
		{"wrong echo component", true, legacyModeEcho(0), false},
		{"echo bad checksum", true, bad, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &fakePort{replies: [][]byte{tc.reply}}
			ota := echo(stream, false)
			s := session{attachment: attachment{kind: rf}, config: cfg, ota: ota}

			err := s.program(t.Context(), img, io.Discard, tc.legacy)
			if !tc.ok {
				if err == nil || len(ota.writes) != 0 {
					t.Fatalf("err=%v, transfers=%d", err, len(ota.writes))
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if len(cfg.writes) != 1 || !bytes.Equal(cfg.writes[0], configRequest(0x1f, 3, 1, 0x23)) {
				t.Fatal("unexpected RF mode request")
			}

			if len(ota.writes) != len(stream) {
				t.Fatalf("transferred %d of %d reports", len(ota.writes), len(stream))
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

		s, cfg, _ := probeFixture(dongle, main, 0x0467, mode)
		h := cfg.replies[1][1:]
		h[31] -= h[17] + h[18]

		if id, err := probe(t.Context(), s); err != nil || id.version != 0x0467 {
			t.Fatalf("old receiver with %04x: %+v %v", main, id, err)
		}
	}

	for _, kind := range []target{rf, dongle} {
		for _, change := range []string{"mode", "version", "extra"} {
			s, cfg, _ := probeFixture(kind, 0x7228, 0x0467, 1)
			h := cfg.replies[1][1:]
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
