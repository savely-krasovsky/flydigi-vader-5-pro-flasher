package main

import (
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func currentSession(kind target) (*session, *testkit.Port, *testkit.Port) {
	return sessionWith(kind, 0x7228, map[target]uint16{rf: 0x1048, dongle: 0x0485}[kind], map[target]byte{rf: 0, dongle: 1}[kind])
}

func sessionWith(kind target, main, version uint16, mode byte) (*session, *testkit.Port, *testkit.Port) {
	cfg, ota := testkit.ProbePorts(string(kind), main, version, mode)

	return &session{attachment: attachment{kind: kind}, config: cfg, ota: ota}, cfg, ota
}
