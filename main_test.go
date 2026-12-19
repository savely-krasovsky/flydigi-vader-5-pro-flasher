package main

import (
	"context"
	"io"
	"slices"
	"testing"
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
		{"flash"}, {"flash", "a.bin"}, {"flash", "--dry-run", "a.bin"}, {"flash", "mcu", "main.bin"}, {"flash", "", "a.bin"},
		{"flash", "rf", ""}, {"flash", "rf", "--dry-run"}, {"flash", "rf", "a.bin", "b.bin"}, {"flash", "--force", "rf", "a.bin"},
		{"flash", "--dry-run=maybe", "rf", "a.bin"},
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
		{[]string{"verify", "a.bin"}, options{cmd: "verify", path: "a.bin"}},
		{[]string{"verify", "dongle", "a.bin"}, options{cmd: "verify", target: dongle, path: "a.bin"}},
		{[]string{"verify", "main", "a.bin"}, options{cmd: "verify", target: mainChip, path: "a.bin"}},
		{[]string{"flash", "main", "a.bin"}, options{cmd: "flash", target: mainChip, path: "a.bin"}},
		{[]string{"flash", "rf", "a.bin"}, options{cmd: "flash", target: rf, path: "a.bin"}},
		{[]string{"flash", "--dry-run", "dongle", "a.bin"}, options{cmd: "flash", target: dongle, path: "a.bin", dry: true}},
		// A trailing flag must never turn a dry run into a write.
		{[]string{"flash", "rf", "a.bin", "--dry-run"}, options{cmd: "flash", target: rf, path: "a.bin", dry: true}},
	} {
		if plans, err := parse(t, tc.args...); err != nil || !slices.Equal(plans, []options{tc.want}) {
			t.Errorf("%q: %+v, %v", tc.args, plans, err)
		}
	}
}
