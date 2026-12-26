package update

import (
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/testkit"
)

func currentSession(kind firmware.Target) (*device.Session, *testkit.Port, *testkit.Port) {
	return sessionWith(kind, 0x7228, map[firmware.Target]uint16{firmware.RF: 0x1048, firmware.Dongle: 0x0485}[kind], map[firmware.Target]byte{firmware.RF: 0, firmware.Dongle: 1}[kind])
}

func sessionWith(kind firmware.Target, main, version uint16, mode byte) (*device.Session, *testkit.Port, *testkit.Port) {
	cfg, ota := testkit.ProbePorts(string(kind), main, version, mode)

	return &device.Session{Attachment: device.Attachment{Kind: kind}, Config: cfg, OTA: ota}, cfg, ota
}
