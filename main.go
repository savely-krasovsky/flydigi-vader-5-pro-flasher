// Command flydigi-vader-5-pro-flasher inspects and updates the chips of a Vader 5 Pro F5.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"syscall"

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

type options struct {
	cmd    string
	target firmware.Target
	path   string
	// output is the new file of a backup, a dump or a pack.
	output string
	// source is the backup verify-written compares with, or the template of pack.
	source string
	dry    bool
	// Flash range of a dump.
	start, size uint32
}

// noArgs is the action of a command that takes nothing.
func noArgs(name string, execute func(context.Context, options) error) cli.ActionFunc {
	return func(ctx context.Context, c *cli.Command) error {
		if c.Args().Present() {
			return fmt.Errorf("%s takes no arguments", name)
		}

		return execute(ctx, options{cmd: name})
	}
}

// siCommands are the developer commands for an SI chip in loader mode.
func siCommands(execute func(context.Context, options) error) []*cli.Command {
	return []*cli.Command{
		{
			Name:   "restart",
			Usage:  "start the firmware of an SI chip that was left in loader mode",
			Action: noArgs("si restart", execute),
		},
		{
			Name:   "loader-info",
			Usage:  "check that an SI chip in loader mode answers",
			Action: noArgs("si loader-info", execute),
		},
		{
			Name:   "probe-ram",
			Usage:  "write, read back and restore one block of RAM of an SI chip in loader mode",
			Action: noArgs("si probe-ram", execute),
		},
		{
			Name:      "dump-rom",
			Usage:     "save the mask ROM of an SI chip in loader mode, before its loader is started",
			ArgsUsage: "FILE",
			Action: func(ctx context.Context, c *cli.Command) error {
				if c.NArg() != 1 || c.Args().First() == "" {
					return errors.New("si dump-rom needs one output file")
				}

				return execute(ctx, options{cmd: "si dump-rom", output: c.Args().First()})
			},
		},
		{
			Name:      "verify-written",
			Usage:     "after an interrupted SI write: compare the flash with the image and the backup, without writing or restarting",
			ArgsUsage: "IMAGE BACKUP",
			Action: func(ctx context.Context, c *cli.Command) error {
				if c.NArg() != 2 || c.Args().Get(0) == "" || c.Args().Get(1) == "" {
					return errors.New("si verify-written needs the image that was written and the backup saved before it")
				}

				return execute(ctx, options{cmd: "si verify-written", path: c.Args().Get(0), source: c.Args().Get(1)})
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
				if c.NArg() != 2 || c.Args().First() == "" || c.Args().Get(1) == "" {
					return errors.New("si pack needs an application and a new output path")
				}

				if c.IsSet("template") && c.String("template") == "" {
					return errors.New("--template needs an original SI UFW")
				}

				return execute(ctx, options{cmd: "si pack", path: c.Args().First(), output: c.Args().Get(1), source: c.String("template")})
			},
		},
	}
}

// newCommand parses the command line and hands a valid plan to execute.
func newCommand(execute func(context.Context, options) error) *cli.Command {
	return &cli.Command{
		Name:                  "flydigi-vader-5-pro-flasher",
		Usage:                 "experimental firmware updater for the Flydigi Vader 5 Pro (F5)",
		Description:           description,
		Version:               toolVersion(),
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
				Action: noArgs("inspect", execute),
			},
			{
				Name:      "verify",
				Usage:     "check an image offline",
				ArgsUsage: "IMAGE",
				Action: func(ctx context.Context, c *cli.Command) error {
					o := options{cmd: "verify"}
					if err := o.setImage(c.Args().Slice()); err != nil {
						return err
					}

					return execute(ctx, o)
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
					o := options{cmd: "flash", dry: c.Bool("dry-run"), output: c.String("backup")}
					if err := o.setImage(c.Args().Slice()); err != nil {
						return err
					}

					if o.output != "" && o.target != "" && o.target != firmware.SI {
						return errors.New("--backup is for an SI image")
					}

					return execute(ctx, o)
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

					return execute(ctx, options{cmd: "backup", target: chip, output: c.Args().Get(1)})
				},
			},
			{
				Name:     "main",
				Usage:    "developer commands for the Main chip",
				Commands: mainCommands(execute),
				Action:   unknownIn("main"),
			},
			{
				Name:     "si",
				Usage:    "developer commands for an SI chip in loader mode",
				Commands: siCommands(execute),
				Action:   unknownIn("si"),
			},
		},
	}
}

// unknownIn is the action of a group of commands that was given no command
// of its own.
func unknownIn(group string) cli.ActionFunc {
	return func(_ context.Context, c *cli.Command) error {
		if c.Args().Present() {
			return fmt.Errorf("unknown command %q, see flydigi-vader-5-pro-flasher %s --help", c.Args().First(), group)
		}

		return cli.ShowSubcommandHelp(c)
	}
}

// mainCommands are the developer commands for the Main chip.
func mainCommands(execute func(context.Context, options) error) []*cli.Command {
	return []*cli.Command{{
		Name:      "dump",
		Usage:     "save any part of the Main flash to a file",
		ArgsUsage: "FILE",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "start", Required: true, Usage: "first address"},
			&cli.StringFlag{Name: "size", Required: true, Usage: "number of bytes"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			o := options{cmd: "main dump", output: c.Args().First()}
			if c.NArg() != 1 || o.output == "" {
				return errors.New("main dump needs one output file")
			}

			for _, f := range []struct {
				name string
				to   *uint32
			}{{"start", &o.start}, {"size", &o.size}} {
				n, err := strconv.ParseUint(c.String(f.name), 0, 32)
				if err != nil {
					return fmt.Errorf("--%s: %w", f.name, err)
				}

				*f.to = uint32(n)
			}

			if err := mainloader.CheckRange(o.start, o.size); err != nil {
				return err
			}

			return execute(ctx, o)
		},
	}}
}

// setImage takes the image path, optionally after the target the user expects
// it to be for.
func (o *options) setImage(args []string) error {
	targets := []string{string(firmware.Main), string(firmware.RF), string(firmware.Dongle), string(firmware.SI)}

	if len(args) == 1 && !slices.Contains(targets, args[0]) {
		args = []string{"", args[0]}
	} else if len(args) == 2 && !slices.Contains(targets, args[0]) {
		return errors.New("target must be main, rf, dongle or si")
	}

	if len(args) != 2 || args[1] == "" {
		return fmt.Errorf("%s needs one image file, optionally after its target (main, rf, dongle or si)", o.cmd)
	}

	o.target, o.path = firmware.Target(args[0]), args[1]

	return nil
}

func execute(ctx context.Context, o options) error {
	switch o.cmd {
	case "inspect":
		return update.Inspect(ctx)
	case "verify", "flash":
		img, err := update.ReadImage(o.path, o.target)
		if err != nil {
			return err
		}

		if o.cmd == "flash" {
			return update.Flash(ctx, img, update.Options{DryRun: o.dry, Backup: o.output, Confirm: confirm})
		}

		out.Done(out.Stdout, "the %s image passed the offline checks.", img.Target)

		return nil
	case "backup":
		return update.Backup(ctx, o.target, o.output)
	case "main dump":
		return update.Dump(ctx, update.DumpOptions{Path: o.output, Start: o.start, Size: o.size})
	case "si restart":
		return si.Restart(ctx)
	case "si loader-info":
		return si.LoaderInfo(ctx)
	case "si probe-ram":
		return si.CheckRAM(ctx)
	case "si dump-rom":
		return si.DumpROM(ctx, o.output)
	case "si verify-written":
		return si.VerifyWritten(ctx, o.path, o.source)
	case "si pack":
		return packSI(o)
	}

	return fmt.Errorf("unknown command %q", o.cmd)
}

func main() {
	// An interrupted command gets the chance to leave the device in a state
	// it can name.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	interrupted = ctx.Done()

	err := newCommand(execute).Run(ctx, os.Args)

	stop()

	if err != nil {
		out.Fail(err)
		os.Exit(1)
	}
}
