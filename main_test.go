package main

import (
	"context"
	"io"
	"slices"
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
		{"unknown"}, {"inspect", "dongle"}, {"verify"}, {"verify", ""}, {"verify", "mcu", "a.bin"}, {"verify", "", "a.bin", "b.bin"},
		{"flash"}, {"flash", "mcu", "main.bin"}, {"flash", "", "a.bin"}, {"flash", ""},
		{"flash", "rf", ""}, {"flash", "rf", "--dry-run"}, {"flash", "rf", "a.bin", "b.bin"}, {"flash", "--force", "rf", "a.bin"},
		{"flash", "--dry-run=maybe", "rf", "a.bin"}, {"flash", "--backup", "b.bin", "main", "a.bin"},
		{"flash", "--loader", "l.bin", "si", "a.ufw"}, {"flash", "--source", "old.ufw", "si", "a.ufw"},
		{"backup"}, {"backup", "rf"}, {"backup", "out.bin"}, {"backup", "si", "a.bin", "b.bin"}, {"backup", "main", "a.bin", "b.bin"},
		{"backup-si", "loader.bin", "backup.bin"}, {"enter-si-loader"}, {"pack-si", "app.bin", "out.ufw"},
		{"si", "unknown"}, {"si", "restart", "port"}, {"si", "loader-info", "port"}, {"si", "probe-ram", "port"},
		{"si", "dump-rom"}, {"si", "dump-rom", "a", "b"}, {"si", "verify-written", "a.ufw"}, {"si", "verify-written", "a", "b", "c"},
		{"si", "pack"}, {"si", "pack", "app.bin"}, {"si", "pack", "app.bin", ""}, {"si", "pack", "", "out.ufw"},
		{"si", "pack", "a", "b", "c"}, {"si", "pack", "--template=", "a", "b"}, {"si", "pack", "--custom", "app.bin", "out.ufw"},
		{"dump", "a.bin"}, {"main", "unknown"}, {"main", "dump"}, {"main", "dump", "a.bin"}, {"main", "dump", "--start", "0x08000000", "a.bin"},
		{"main", "dump", "--start", "0x08000000", "--size", "16", ""}, {"main", "dump", "--start", "0x08000000", "--size", "16", "a.bin", "b.bin"},
		{"main", "dump", "--start", "x", "--size", "16", "a.bin"}, {"main", "dump", "--start", "0x08000000", "--size", "0", "a.bin"},
		{"main", "dump", "--start", "0x07ffffff", "--size", "16", "a.bin"}, {"main", "dump", "--start", "0x20000000", "--size", "16", "a.bin"},
		{"main", "dump", "--start", "0x08000000", "--size", "0x100001", "a.bin"}, {"main", "dump", "--start", "0x080fffff", "--size", "2", "a.bin"},
		{"main", "dump", "--start", "0x100000000", "--size", "16", "a.bin"},
	} {
		if plans, err := parse(t, args...); err == nil || len(plans) != 0 {
			t.Errorf("accepted %q: %+v", args, plans)
		}
	}

	for _, args := range [][]string{{}, {"--help"}, {"--version"}, {"flash", "--help"}, {"si"}, {"si", "--help"}} {
		if plans, err := parse(t, args...); err != nil || len(plans) != 0 {
			t.Errorf("%q: %+v, %v", args, plans, err)
		}
	}

	for _, tc := range []struct {
		args []string
		want options
	}{
		{[]string{"inspect"}, options{cmd: "inspect"}},
		{[]string{"verify", "a.bin"}, options{cmd: "verify", path: "a.bin"}},
		{[]string{"verify", "dongle", "a.bin"}, options{cmd: "verify", target: firmware.Dongle, path: "a.bin"}},
		{[]string{"verify", "main", "a.bin"}, options{cmd: "verify", target: firmware.Main, path: "a.bin"}},
		{[]string{"verify", "si", "a.ufw"}, options{cmd: "verify", target: firmware.SI, path: "a.ufw"}},
		{[]string{"flash", "a.bin"}, options{cmd: "flash", path: "a.bin"}},
		{[]string{"flash", "--dry-run", "a.bin"}, options{cmd: "flash", path: "a.bin", dry: true}},
		{[]string{"flash", "main", "a.bin"}, options{cmd: "flash", target: firmware.Main, path: "a.bin"}},
		{[]string{"flash", "rf", "a.bin"}, options{cmd: "flash", target: firmware.RF, path: "a.bin"}},
		{[]string{"flash", "--dry-run", "dongle", "a.bin"}, options{cmd: "flash", target: firmware.Dongle, path: "a.bin", dry: true}},
		{[]string{"flash", "si", "si.bin"}, options{cmd: "flash", target: firmware.SI, path: "si.bin"}},
		{[]string{"flash", "si", "a.ufw", "--dry-run"}, options{cmd: "flash", target: firmware.SI, path: "a.ufw", dry: true}},
		{[]string{"flash", "--backup", "dump.bin", "si", "new.ufw"}, options{cmd: "flash", target: firmware.SI, path: "new.ufw", output: "dump.bin"}},
		{[]string{"flash", "--backup", "dump.bin", "si.bin"}, options{cmd: "flash", path: "si.bin", output: "dump.bin"}},
		{[]string{"backup", "si"}, options{cmd: "backup", target: firmware.SI}},
		{[]string{"backup", "si", "dump.bin"}, options{cmd: "backup", target: firmware.SI, output: "dump.bin"}},
		{[]string{"si", "restart"}, options{cmd: "si restart"}},
		{[]string{"si", "loader-info"}, options{cmd: "si loader-info"}},
		{[]string{"si", "probe-ram"}, options{cmd: "si probe-ram"}},
		{[]string{"si", "dump-rom", "rom.bin"}, options{cmd: "si dump-rom", output: "rom.bin"}},
		{[]string{"si", "verify-written", "new.ufw", "before.bin"}, options{cmd: "si verify-written", path: "new.ufw", source: "before.bin"}},
		{[]string{"si", "pack", "app.bin", "out.ufw"}, options{cmd: "si pack", path: "app.bin", output: "out.ufw"}},
		{[]string{"si", "pack", "--template", "stock.ufw", "app.bin", "out.ufw"}, options{cmd: "si pack", path: "app.bin", output: "out.ufw", source: "stock.ufw"}},
		{[]string{"backup", "main"}, options{cmd: "backup", target: firmware.Main}},
		{[]string{"backup", "main", "boot.bin"}, options{cmd: "backup", target: firmware.Main, output: "boot.bin"}},
		{[]string{"main", "dump", "--start", "0x080e0000", "--size", "131072", "env.bin"}, options{cmd: "main dump", output: "env.bin", start: 0x080e0000, size: 0x20000}},
		// A trailing flag must never turn a dry run into a write.
		{[]string{"flash", "rf", "a.bin", "--dry-run"}, options{cmd: "flash", target: firmware.RF, path: "a.bin", dry: true}},
	} {
		if plans, err := parse(t, tc.args...); err != nil || !slices.Equal(plans, []options{tc.want}) {
			t.Errorf("%q: %+v, %v", tc.args, plans, err)
		}
	}
}
