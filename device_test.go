package main

import (
	"bytes"
	"io"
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

func probeSession(kind target) (*session, *fakePort, *fakePort) {
	h := reply(1, 130)
	if kind == dongle {
		h[6] = 1
		h[12] = 0x40
	}

	copy(h[15:], []byte{0x72, 0x28, 0x04, 0x85})
	copy(h[27:], []byte{0x10, 0x48})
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
			if err := s.program(t.Context(), img, io.Discard); err != nil {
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
		if s.program(t.Context(), img, io.Discard) == nil || len(c.writes) != 1 || len(p.writes) > 0 {
			t.Fatal("RF mode rejection was not terminal")
		}
	}

	s, c, p := probeSession(dongle)
	if s.program(t.Context(), img, io.Discard) == nil || len(c.writes)+len(p.writes) != 0 {
		t.Fatal("RF image sent to receiver")
	}
}
