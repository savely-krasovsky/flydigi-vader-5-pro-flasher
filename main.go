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
	"time"

	"github.com/urfave/cli/v3"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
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
	// output is the backup of an SI flash, a dump or a packed file.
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
				Usage:     "save the whole flash of the SI chip, without writing to it",
				ArgsUsage: "si [FILE]",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() < 1 || c.NArg() > 2 || c.Args().First() != "si" {
						return errors.New("backup takes `si` and an optional new file; for the Main flash see dump")
					}

					return execute(ctx, options{cmd: "backup", target: firmware.SI, output: c.Args().Get(1)})
				},
			},
			{
				Name:      "dump",
				Usage:     "save a part of the Main flash to a file, by default the boot code",
				ArgsUsage: "FILE.bin",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "start", Value: fmt.Sprintf("%#x", mainloader.FlashBase), Usage: "first address"},
					&cli.StringFlag{Name: "size", Value: fmt.Sprintf("%#x", mainloader.BootSize), Usage: "number of bytes"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					o := options{cmd: "dump", path: c.Args().First()}
					if c.NArg() != 1 || o.path == "" {
						return errors.New("dump needs one output file")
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
			},
			{
				Name:     "si",
				Usage:    "developer commands for an SI chip in loader mode",
				Commands: siCommands(execute),
				Action: func(_ context.Context, c *cli.Command) error {
					if c.Args().Present() {
						return fmt.Errorf("unknown command %q, see flydigi-vader-5-pro-flasher si --help", c.Args().First())
					}

					return cli.ShowSubcommandHelp(c)
				},
			},
		},
	}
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

// inspect shows the connected device. Without one it looks for an SI chip
// that an interrupted command left in loader mode.
func inspect(ctx context.Context) error {
	err := update.Run(ctx, nil, update.Options{})
	if !errors.Is(err, device.ErrNotFound) {
		return err
	}

	if port, portErr := si.LoaderPort(); portErr == nil {
		return fmt.Errorf(
			"no controller answers, but its SI chip is in loader mode at %s; run `si restart` to start its firmware, or `flash IMAGE` to write it",
			port,
		)
	}

	return err
}

// backupPath is the file an SI backup goes to.
func backupPath(path string) string {
	if path == "" {
		return si.DefaultBackupName(time.Now())
	}

	return path
}

func executeSI(ctx context.Context, o options) error {
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()

	switch o.cmd {
	case "backup":
		return si.Backup(ctx, backupPath(o.output))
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

// readImage reads the image of a command and prints what it is. The image
// tells which chip it is for; a target, if one was given, has to agree.
func readImage(o options) (*firmware.Image, error) {
	img, err := firmware.Read(o.path)

	note := ""

	if err != nil || img.Target == firmware.SI {
		// What is no image of another chip may be an SI application.
		siImg, siNote, siErr := si.CheckImage(o.path)
		if siErr == nil {
			img, note, err = siImg, siNote, nil
		} else if err == nil || o.target == firmware.SI {
			err = siErr
		}
	}

	if err != nil {
		return nil, err
	}

	if o.target != "" && img.Target != o.target {
		return nil, fmt.Errorf("image is for %s, requested %s", img.Target, o.target)
	}

	fmt.Fprintf(out.Stdout, "Image: %s, %d bytes", img.Target, len(img.Data))

	switch img.Target {
	case firmware.SI:
		fmt.Fprintf(out.Stdout, ", %s", note)
	case firmware.Main:
		fmt.Fprintf(out.Stdout, ", CRC %08x", img.CRC)
	default:
		fmt.Fprintf(out.Stdout, ", CRC %08x, %d HID reports", img.CRC, len(device.Reports(img.Data)))
	}

	fmt.Fprintf(out.Stdout, "\nSHA-256: %x\n", img.Digest)

	return img, nil
}

func execute(ctx context.Context, o options) error {
	switch o.cmd {
	case "inspect":
		return inspect(ctx)
	case "dump":
		return update.Dump(ctx, update.DumpOptions{Path: o.path, Start: o.start, Size: o.size})
	case "verify", "flash":
	default:
		return executeSI(ctx, o)
	}

	img, err := readImage(o)
	if err != nil {
		return err
	}

	if o.cmd == "verify" {
		out.Done(out.Stdout, "the %s image passed the offline checks. They cannot tell whether it starts.", img.Target)

		return nil
	}

	if o.output != "" && img.Target != firmware.SI {
		return errors.New("--backup is for an SI image")
	}

	if img.Target == firmware.SI && !o.dry {
		ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer cancel()

		return si.Flash(ctx, si.FlashOptions{Image: o.path, Backup: backupPath(o.output), Confirm: confirm})
	}

	return update.Run(ctx, img, update.Options{Write: !o.dry, Confirm: confirm})
}

func main() {
	if err := newCommand(execute).Run(context.Background(), os.Args); err != nil {
		out.Fail(err)
		os.Exit(1)
	}
}
