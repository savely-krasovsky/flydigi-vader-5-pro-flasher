package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
)

// recorder notes what the command line asked for instead of doing it.
type recorder struct{ calls [][]string }

func (r *recorder) note(args ...any) error {
	call := make([]string, len(args))
	for i, a := range args {
		call[i] = fmt.Sprint(a)
	}

	r.calls = append(r.calls, call)

	return nil
}

func (r *recorder) Inspect(context.Context) error { return r.note("inspect") }

func (r *recorder) Verify(_ context.Context, want firmware.Target, image string) error {
	return r.note("verify", want, image)
}

func (r *recorder) Flash(_ context.Context, want firmware.Target, image string, dryRun bool, backup string) error {
	return r.note("flash", want, image, dryRun, backup)
}

func (r *recorder) Backup(_ context.Context, chip firmware.Target, file string) error {
	return r.note("backup", chip, file)
}

func (r *recorder) MainDump(_ context.Context, file string, start, size uint32) error {
	return r.note("main dump", file, start, size)
}

func (r *recorder) SIRestart(context.Context) error    { return r.note("si restart") }
func (r *recorder) SILoaderInfo(context.Context) error { return r.note("si loader-info") }
func (r *recorder) SIProbeRAM(context.Context) error   { return r.note("si probe-ram") }

func (r *recorder) SIDumpROM(_ context.Context, file string) error {
	return r.note("si dump-rom", file)
}

func (r *recorder) SIVerifyWritten(_ context.Context, image, backup string) error {
	return r.note("si verify-written", image, backup)
}

func (r *recorder) SIPack(_ context.Context, app, output, template string) error {
	return r.note("si pack", app, output, template)
}

func parse(t *testing.T, args ...string) ([][]string, error) {
	t.Helper()

	var r recorder

	c := newCommand(&r, "test")
	c.Writer, c.ErrWriter = io.Discard, io.Discard
	err := c.Run(t.Context(), append([]string{"flydigi-vader-5-pro-flasher"}, args...))

	return r.calls, err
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
		want []string
	}{
		{[]string{"inspect"}, []string{"inspect"}},
		{[]string{"verify", "a.bin"}, []string{"verify", "", "a.bin"}},
		{[]string{"verify", "dongle", "a.bin"}, []string{"verify", "dongle", "a.bin"}},
		{[]string{"verify", "main", "a.bin"}, []string{"verify", "main", "a.bin"}},
		{[]string{"verify", "si", "a.ufw"}, []string{"verify", "si", "a.ufw"}},
		{[]string{"flash", "a.bin"}, []string{"flash", "", "a.bin", "false", ""}},
		{[]string{"flash", "--dry-run", "a.bin"}, []string{"flash", "", "a.bin", "true", ""}},
		{[]string{"flash", "main", "a.bin"}, []string{"flash", "main", "a.bin", "false", ""}},
		{[]string{"flash", "rf", "a.bin"}, []string{"flash", "rf", "a.bin", "false", ""}},
		{[]string{"flash", "--dry-run", "dongle", "a.bin"}, []string{"flash", "dongle", "a.bin", "true", ""}},
		{[]string{"flash", "si", "si.bin"}, []string{"flash", "si", "si.bin", "false", ""}},
		{[]string{"flash", "si", "a.ufw", "--dry-run"}, []string{"flash", "si", "a.ufw", "true", ""}},
		{[]string{"flash", "--backup", "dump.bin", "si", "new.ufw"}, []string{"flash", "si", "new.ufw", "false", "dump.bin"}},
		{[]string{"flash", "--backup", "dump.bin", "si.bin"}, []string{"flash", "", "si.bin", "false", "dump.bin"}},
		{[]string{"backup", "si"}, []string{"backup", "si", ""}},
		{[]string{"backup", "si", "dump.bin"}, []string{"backup", "si", "dump.bin"}},
		{[]string{"si", "restart"}, []string{"si restart"}},
		{[]string{"si", "loader-info"}, []string{"si loader-info"}},
		{[]string{"si", "probe-ram"}, []string{"si probe-ram"}},
		{[]string{"si", "dump-rom", "rom.bin"}, []string{"si dump-rom", "rom.bin"}},
		{[]string{"si", "verify-written", "new.ufw", "before.bin"}, []string{"si verify-written", "new.ufw", "before.bin"}},
		{[]string{"si", "pack", "app.bin", "out.ufw"}, []string{"si pack", "app.bin", "out.ufw", ""}},
		{[]string{"si", "pack", "--template", "stock.ufw", "app.bin", "out.ufw"}, []string{"si pack", "app.bin", "out.ufw", "stock.ufw"}},
		{[]string{"backup", "main"}, []string{"backup", "main", ""}},
		{[]string{"backup", "main", "boot.bin"}, []string{"backup", "main", "boot.bin"}},
		{[]string{"main", "dump", "--start", "0x080e0000", "--size", "131072", "env.bin"}, []string{"main dump", "env.bin", "135135232", "131072"}},
		// A trailing flag must never turn a dry run into a write.
		{[]string{"flash", "rf", "a.bin", "--dry-run"}, []string{"flash", "rf", "a.bin", "true", ""}},
	} {
		if plans, err := parse(t, tc.args...); err != nil || len(plans) != 1 || !slices.Equal(plans[0], tc.want) {
			t.Errorf("%q: %+v, %v", tc.args, plans, err)
		}
	}
}
