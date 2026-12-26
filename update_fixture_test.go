package main

func currentSession(kind target) (*session, *fakePort, *fakePort) {
	return sessionWith(kind, 0x7228, map[target]uint16{rf: 0x1048, dongle: 0x0485}[kind], map[target]byte{rf: 0, dongle: 1}[kind])
}

func sessionWith(kind target, main, version uint16, mode byte) (*session, *fakePort, *fakePort) {
	cfg, ota := probePorts(string(kind), main, version, mode)

	return &session{attachment: attachment{kind: kind}, config: cfg, ota: ota}, cfg, ota
}
