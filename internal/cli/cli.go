// Package cli is the command line of the flasher: it checks the arguments of
// a command and calls what the command does.
package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/si"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/update"
)

const description = `Only the selected chip is updated.

Targets:
  main    main processor of the controller, connected with a data cable
  rf      radio processor of the controller, connected with a data cable
  dongle  USB receiver, connected alone with the controller paired
  si      companion JieLi processor of the controller, connected with a data cable
          (Linux and Windows, administrator terminal)

The image tells which chip it is for. A target in front of it is optional and
only checked against the image.`

// actions are what the commands do once their arguments are in order. The
// tests replace them to see what a command line asks for.
type actions interface {
	Inspect(ctx context.Context) error
	// Verify and Flash take the chip the user expects the image to be for,
	// or none.
	Verify(ctx context.Context, want firmware.Target, image string) error
	Flash(ctx context.Context, want firmware.Target, image string, dryRun bool, backup string) error
	Backup(ctx context.Context, chip firmware.Target, file string) error
	MainDump(ctx context.Context, file string, start, size uint32) error
	SIRestart(ctx context.Context) error
	SILoaderInfo(ctx context.Context) error
	SIProbeRAM(ctx context.Context) error
	SIDumpROM(ctx context.Context, file string) error
	SIVerifyWritten(ctx context.Context, image, backup string) error
	SIPack(ctx context.Context, app, output, template string) error
}

// Build is what the program was built with.
type Build struct {
	Version string
	// SIComponents returns the vendor parts of an SI image that were built
	// in, for `si pack` without a template.
	SIComponents func() (map[string][]byte, error)
}

// Run runs the command line args, whose first word is the program.
func Run(ctx context.Context, args []string, b Build) error {
	return newCommand(flasher{b}, b.Version).Run(ctx, args)
}

// flasher does the commands on the connected device.
type flasher struct{ build Build }

func (flasher) Inspect(ctx context.Context) error { return update.Inspect(ctx) }

func (flasher) Verify(_ context.Context, want firmware.Target, image string) error {
	img, err := update.ReadImage(image, want)
	if err != nil {
		return err
	}

	out.Done(out.Stdout, "the %s image passed the offline checks.", img.Target)

	return nil
}

func (flasher) Flash(ctx context.Context, want firmware.Target, image string, dryRun bool, backup string) error {
	img, err := update.ReadImage(image, want)
	if err != nil {
		return err
	}

	return update.Flash(ctx, img, update.Options{
		DryRun:  dryRun,
		Backup:  backup,
		Confirm: func(img *firmware.Image) error { return confirm(ctx, img) },
	})
}

func (flasher) Backup(ctx context.Context, chip firmware.Target, file string) error {
	return update.Backup(ctx, chip, file)
}

func (flasher) MainDump(ctx context.Context, file string, start, size uint32) error {
	return update.Dump(ctx, update.DumpOptions{Path: file, Start: start, Size: size})
}

func (flasher) SIRestart(ctx context.Context) error    { return si.Restart(ctx) }
func (flasher) SILoaderInfo(ctx context.Context) error { return si.LoaderInfo(ctx) }
func (flasher) SIProbeRAM(ctx context.Context) error   { return si.CheckRAM(ctx) }

func (flasher) SIDumpROM(ctx context.Context, file string) error { return si.DumpROM(ctx, file) }

func (flasher) SIVerifyWritten(ctx context.Context, image, backup string) error {
	return si.VerifyWritten(ctx, image, backup)
}

func (f flasher) SIPack(_ context.Context, app, output, template string) error {
	return packSI(app, output, template, f.build.SIComponents)
}

// name is a command as the user typed it, without the program.
func name(c *cli.Command) string {
	return strings.TrimPrefix(c.FullName(), c.Root().Name+" ")
}

// files returns the arguments of a command that takes exactly n of them,
// none empty.
func files(c *cli.Command, n int, needs string) ([]string, error) {
	args := c.Args().Slice()
	if len(args) != n || slices.Contains(args, "") {
		return nil, fmt.Errorf("%s needs %s", name(c), needs)
	}

	return args, nil
}

// bare is the action of a command that takes no arguments.
func bare(do func(context.Context) error) cli.ActionFunc {
	return func(ctx context.Context, c *cli.Command) error {
		if c.Args().Present() {
			return fmt.Errorf("%s takes no arguments", name(c))
		}

		return do(ctx)
	}
}

// group is a command that only holds other commands.
func group(name, usage string, commands ...*cli.Command) *cli.Command {
	return &cli.Command{
		Name:     name,
		Usage:    usage,
		Commands: commands,
		Action: func(_ context.Context, c *cli.Command) error {
			if c.Args().Present() {
				return fmt.Errorf("unknown command %q, see %s --help", c.Args().First(), c.FullName())
			}

			return cli.ShowSubcommandHelp(c)
		},
	}
}

// image takes the image path of a command, optionally after the chip the
// user expects it to be for.
func image(c *cli.Command) (firmware.Target, string, error) {
	targets := []string{string(firmware.Main), string(firmware.RF), string(firmware.Dongle), string(firmware.SI)}
	args := c.Args().Slice()

	if len(args) == 1 && !slices.Contains(targets, args[0]) {
		args = []string{"", args[0]}
	} else if len(args) == 2 && !slices.Contains(targets, args[0]) {
		return "", "", errors.New("target must be main, rf, dongle or si")
	}

	if len(args) != 2 || args[1] == "" {
		return "", "", fmt.Errorf("%s needs one image file, optionally after its target (main, rf, dongle or si)", c.Name)
	}

	return firmware.Target(args[0]), args[1], nil
}

// address reads a flag that holds a 32-bit number in any base.
func address(c *cli.Command, flag string) (uint32, error) {
	n, err := strconv.ParseUint(c.String(flag), 0, 32)
	if err != nil {
		return 0, fmt.Errorf("--%s: %w", flag, err)
	}

	return uint32(n), nil
}

func mainCommands(do actions) []*cli.Command {
	return []*cli.Command{{
		Name:      "dump",
		Usage:     "save any part of the Main flash to a file",
		ArgsUsage: "FILE",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "start", Required: true, Usage: "first address"},
			&cli.StringFlag{Name: "size", Required: true, Usage: "number of bytes"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			args, err := files(c, 1, "one output file")
			if err != nil {
				return err
			}

			start, err := address(c, "start")
			if err != nil {
				return err
			}

			size, err := address(c, "size")
			if err != nil {
				return err
			}

			if err := mainloader.CheckRange(start, size); err != nil {
				return err
			}

			return do.MainDump(ctx, args[0], start, size)
		},
	}}
}

func siCommands(do actions) []*cli.Command {
	return []*cli.Command{
		{
			Name:   "restart",
			Usage:  "start the firmware of an SI chip that was left in loader mode",
			Action: bare(do.SIRestart),
		},
		{
			Name:   "loader-info",
			Usage:  "check that an SI chip in loader mode answers",
			Action: bare(do.SILoaderInfo),
		},
		{
			Name:   "probe-ram",
			Usage:  "write, read back and restore one block of RAM of an SI chip in loader mode",
			Action: bare(do.SIProbeRAM),
		},
		{
			Name:      "dump-rom",
			Usage:     "save the mask ROM of an SI chip in loader mode, before its loader is started",
			ArgsUsage: "FILE",
			Action: func(ctx context.Context, c *cli.Command) error {
				args, err := files(c, 1, "one output file")
				if err != nil {
					return err
				}

				return do.SIDumpROM(ctx, args[0])
			},
		},
		{
			Name:      "verify-written",
			Usage:     "after an interrupted SI write: compare the flash with the image and the backup, without writing or restarting",
			ArgsUsage: "IMAGE BACKUP",
			Action: func(ctx context.Context, c *cli.Command) error {
				args, err := files(c, 2, "the image that was written and the backup saved before it")
				if err != nil {
					return err
				}

				return do.SIVerifyWritten(ctx, args[0], args[1])
			},
		},
		{
			Name:      "pack",
			Usage:     "rebuild a factory SI UFW offline from its application",
			ArgsUsage: "APP.bin OUTPUT.ufw",
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "template", Usage: "original SI UFW supplying the vendor components (overrides embedded files)"},
			},
			Action: func(ctx context.Context, c *cli.Command) error {
				args, err := files(c, 2, "an application and a new output path")
				if err != nil {
					return err
				}

				if c.IsSet("template") && c.String("template") == "" {
					return errors.New("--template needs an original SI UFW")
				}

				return do.SIPack(ctx, args[0], args[1], c.String("template"))
			},
		},
	}
}

// newCommand is the command line. Every command checks its arguments and
// hands them to its action.
func newCommand(do actions, version string) *cli.Command {
	return &cli.Command{
		Name:                  "flydigi-vader-5-pro-flasher",
		Usage:                 "experimental firmware updater for the Flydigi Vader 5 Pro (F5)",
		Description:           description,
		Version:               version,
		Suggest:               true,
		EnableShellCompletion: true,
		Action: func(_ context.Context, c *cli.Command) error {
			if c.Args().Present() {
				return fmt.Errorf("unknown command %q, see flydigi-vader-5-pro-flasher --help", c.Args().First())
			}

			return cli.ShowRootCommandHelp(c)
		},
		Commands: []*cli.Command{
			{
				Name:   "inspect",
				Usage:  "show the connected device, its versions and active image CRC",
				Action: bare(do.Inspect),
			},
			{
				Name:      "verify",
				Usage:     "check an image offline",
				ArgsUsage: "IMAGE",
				Action: func(ctx context.Context, c *cli.Command) error {
					want, path, err := image(c)
					if err != nil {
						return err
					}

					return do.Verify(ctx, want, path)
				},
			},
			{
				Name:      "flash",
				Usage:     "write an image to the connected device",
				ArgsUsage: "IMAGE",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "dry-run", Usage: "check the image and the device, write nothing"},
					&cli.StringFlag{Name: "backup", Usage: "file for the SI flash as it was (si only; default si-backup-DATE-TIME.bin)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					want, path, err := image(c)
					if err != nil {
						return err
					}

					if c.String("backup") != "" && want != "" && want != firmware.SI {
						return errors.New("--backup is for an SI image")
					}

					return do.Flash(ctx, want, path, c.Bool("dry-run"), c.String("backup"))
				},
			},
			{
				Name:      "backup",
				Usage:     "save what no image file holds: the Main boot code, or the whole flash of the SI chip",
				ArgsUsage: "main|si [FILE]",
				Action: func(ctx context.Context, c *cli.Command) error {
					chip := firmware.Target(c.Args().First())
					if c.NArg() < 1 || c.NArg() > 2 || (chip != firmware.Main && chip != firmware.SI) {
						return errors.New("backup takes `main` or `si` and an optional new file")
					}

					return do.Backup(ctx, chip, c.Args().Get(1))
				},
			},
			group("main", "developer commands for the Main chip", mainCommands(do)...),
			group("si", "developer commands for an SI chip in loader mode", siCommands(do)...),
		},
	}
}
