package main

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

func parse(t *testing.T, args ...string) ([]options, error) {
	t.Helper()

	var plans []options

	c := newCommand(func(_ context.Context, o options) error {
		plans = append(plans, o)
		return nil
	})
	c.Writer, c.ErrWriter = io.Discard, io.Discard
	err := c.Run(t.Context(), append([]string{"flydigi-vader-5-pro-flasher"}, args...))

	return plans, err
}

func TestCommandLine(t *testing.T) {
	for _, args := range [][]string{
		{"pack-si"}, {"pack-si", "app.bin"}, {"pack-si", "app.bin", ""}, {"pack-si", "", "out.ufw"},
		{"pack-si", "a", "b", "c"}, {"pack-si", "--template=", "a", "b"}, {"pack-si", "--force", "app.bin", "out.ufw"},
		{"unknown"}, {"backup-si"}, {"backup-si", "loader.bin"}, {"backup-si", "loader.bin", "backup.bin", "extra"}, {"inspect", "dongle"}, {"verify"}, {"verify", ""}, {"verify", "mcu", "a.bin"}, {"verify", "", "a.bin", "b.bin"},
		{"flash"}, {"flash", "a.bin"}, {"flash", "--dry-run", "a.bin"}, {"flash", "mcu", "main.bin"}, {"flash", "", "a.bin"},
		{"flash", "rf", ""}, {"flash", "rf", "--dry-run"}, {"flash", "rf", "a.bin", "b.bin"}, {"flash", "--force", "rf", "a.bin"},
		{"flash", "--dry-run=maybe", "rf", "a.bin"},
		{"dump"}, {"dump", ""}, {"dump", "a.bin", "b.bin"}, {"dump", "--start", "x", "a.bin"}, {"dump", "--size", "0", "a.bin"},
		{"dump", "--start", "0x07ffffff", "a.bin"}, {"dump", "--start", "0x20000000", "a.bin"}, {"dump", "--size", "0x100001", "a.bin"},
		{"dump", "--start", "0x080fffff", "--size", "2", "a.bin"}, {"dump", "--start", "0x100000000", "a.bin"},
	} {
		if plans, err := parse(t, args...); err == nil || len(plans) != 0 {
			t.Errorf("accepted %q: %+v", args, plans)
		}
	}

	for _, args := range [][]string{{}, {"--help"}, {"--version"}, {"flash", "--help"}} {
		if plans, err := parse(t, args...); err != nil || len(plans) != 0 {
			t.Errorf("%q: %+v, %v", args, plans, err)
		}
	}

	for _, tc := range []struct {
		args []string
		want options
	}{
		{[]string{"inspect"}, options{cmd: "inspect"}},
		{[]string{"pack-si", "app.bin", "out.ufw"}, options{cmd: "pack-si", path: "app.bin", output: "out.ufw"}},
		{[]string{"pack-si", "--template", "stock.ufw", "app.bin", "out.ufw"}, options{cmd: "pack-si", path: "app.bin", output: "out.ufw", source: "stock.ufw"}},
		{[]string{"backup-si", "loader.bin", "backup.bin"}, options{cmd: "backup-si", loader: "loader.bin", output: "backup.bin"}},
		{[]string{"backup-si", "--current-main", "loader.bin", "backup.bin"}, options{cmd: "backup-si", loader: "loader.bin", output: "backup.bin", backupCurrent: true}},
		{[]string{"inspect-si-loader", "/sys/devices/usb1/1-1"}, options{cmd: "inspect-si-loader", path: "/sys/devices/usb1/1-1"}},
		{[]string{"probe-si-ram", "/sys/devices/usb1/1-1"}, options{cmd: "probe-si-ram", path: "/sys/devices/usb1/1-1"}},
		{[]string{"verify", "a.bin"}, options{cmd: "verify", path: "a.bin"}},
		{[]string{"verify", "dongle", "a.bin"}, options{cmd: "verify", target: firmware.Dongle, path: "a.bin"}},
		{[]string{"verify", "main", "a.bin"}, options{cmd: "verify", target: firmware.Main, path: "a.bin"}},
		{[]string{"verify", "si", "a.ufw"}, options{cmd: "verify", target: firmware.SI, path: "a.ufw"}},
		{[]string{"flash", "si", "a.ufw", "--dry-run"}, options{cmd: "flash", target: firmware.SI, path: "a.ufw", dry: true}},
		{[]string{"flash", "main", "a.bin"}, options{cmd: "flash", target: firmware.Main, path: "a.bin"}},
		{[]string{"flash", "--loader", "br23.bin", "--source", "old.ufw", "--backup", "dump.bin", "si", "new.ufw"}, options{cmd: "flash", target: firmware.SI, path: "new.ufw", loader: "br23.bin", source: "old.ufw", output: "dump.bin"}},
		{[]string{"flash", "rf", "a.bin"}, options{cmd: "flash", target: firmware.RF, path: "a.bin"}},
		{[]string{"flash", "--dry-run", "dongle", "a.bin"}, options{cmd: "flash", target: firmware.Dongle, path: "a.bin", dry: true}},
		{[]string{"dump", "boot.bin"}, options{cmd: "dump", path: "boot.bin", start: 0x08000000, size: 0x5000}},
		{[]string{"dump", "--start", "0x080e0000", "--size", "131072", "env.bin"}, options{cmd: "dump", path: "env.bin", start: 0x080e0000, size: 0x20000}},
		// A trailing flag must never turn a dry run into a write.
		{[]string{"flash", "rf", "a.bin", "--dry-run"}, options{cmd: "flash", target: firmware.RF, path: "a.bin", dry: true}},
	} {
		if plans, err := parse(t, tc.args...); err != nil || !slices.Equal(plans, []options{tc.want}) {
			t.Errorf("%q: %+v, %v", tc.args, plans, err)
		}
	}
}

func TestSICompatibleSourceCLI(t *testing.T) {
	const p = "stock.ufw"

	c := newCommand(func(_ context.Context, o options) error {
		if !o.compatibleLightingSource {
			t.Fatal("missing explicit opt-in")
		}

		return nil
	})
	if err := c.Run(context.Background(), []string{"flasher", "flash", "--compatible-lighting-source", "--source", p, "si", p}); err != nil {
		t.Fatal(err)
	}

	c = newCommand(func(_ context.Context, o options) error { t.Fatal("SI flag accepted for Main"); return nil })
	if err := c.Run(context.Background(), []string{"flasher", "flash", "--compatible-lighting-source", "main", p}); err == nil || !strings.Contains(err.Error(), "SI flags") {
		t.Fatal(err)
	}
}

func TestSIWrittenCLI(t *testing.T) {
	c := newCommand(func(_ context.Context, o options) error {
		if o.cmd != "verify-si-written" || o.path != "port" || o.source != "target" || o.output != "prior" || o.backupSHA != "hash" {
			t.Fatal(o)
		}

		return nil
	})
	if err := c.Run(context.Background(), []string{"flasher", "verify-si-written", "--backup-sha256", "hash", "port", "target", "prior"}); err != nil {
		t.Fatal(err)
	}
}
