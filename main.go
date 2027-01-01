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

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/device"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/mainloader"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/si"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/update"
)

const description = `Only the selected chip is updated.

Targets:
  main    main processor of the controller, connected with a data cable
  rf      radio processor of the controller, connected with a data cable
  dongle  USB receiver, connected alone with the controller paired
  si      auxiliary JieLi processor (experimental Linux / Windows)`

type options struct {
	cmd                      string
	target                   firmware.Target
	path                     string
	loader, output           string
	source                   string
	dry                      bool
	backupCurrent            bool
	compatibleLightingSource bool

	backupSHA string
	// custom marks a developer image: a flag of pack-si, and the factory
	// 3.6.0.5 UFW that flash-si-open checks one against.
	custom    bool
	reference string
	// Flash range of a dump.
	start, size uint32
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
				Name:  "inspect",
				Usage: "show the connected device, its versions and active image CRC",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Present() {
						return errors.New("inspect takes no arguments")
					}

					return execute(ctx, options{cmd: "inspect"})
				},
			},
			{
				Name:      "inspect-si-loader",
				Usage:     "read-only inquiry of an already-enumerated BR23 loader (Linux/Windows)",
				ArgsUsage: "USB_SYSFS_PORT",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 1 || c.Args().First() == "" {
						return errors.New("inspect-si-loader requires one USB sysfs port")
					}

					return execute(ctx, options{cmd: "inspect-si-loader", path: c.Args().First()})
				},
			},
			{
				Name:      "probe-si-ram",
				Usage:     "verify a single volatile BR23 RAM block (Linux/Windows; no jump or flash)",
				ArgsUsage: "USB_SYSFS_PORT",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 1 || c.Args().First() == "" {
						return errors.New("probe-si-ram requires one USB sysfs port")
					}

					return execute(ctx, options{cmd: "probe-si-ram", path: c.Args().First()})
				},
			},
			{
				Name:      "backup-si",
				Usage:     "enter verified wired F5 mode, save two matching SI flash reads, and verify unchanged normal return; no flash erase/program",
				ArgsUsage: "LOADER OUTPUT",
				Flags:     []cli.Flag{&cli.BoolFlag{Name: "current-main", Usage: "allow the separately verified custom Main 7.2.2.8 GPA6 service entry; stock hardware not yet validated"}},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 2 || c.Args().Get(0) == "" || c.Args().Get(1) == "" {
						return errors.New("backup-si requires a local pinned loader and new private output")
					}

					return execute(ctx, options{cmd: "backup-si", loader: c.Args().Get(0), output: c.Args().Get(1), backupCurrent: c.Bool("current-main")})
				},
			},
			{
				Name:      "dump-si-open",
				Usage:     "read SI twice using the pinned local public BR23 RAM loader (Linux/Windows; no flash write)",
				ArgsUsage: "USB_SYSFS_PORT LOADER OUTPUT",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 3 {
						return errors.New("dump-si-open requires a USB sysfs port, local loader and output")
					}

					a := c.Args().Slice()

					return execute(ctx, options{cmd: "dump-si-open", path: a[0], loader: a[1], output: a[2]})
				},
			},
			{
				Name:      "dump-si-rom",
				Usage:     "developer: save the mask ROM of an SI chip that is in BR23 mode, before a loader is started; no flash access",
				ArgsUsage: "USB_PORT OUTPUT",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 2 || c.Args().Get(0) == "" || c.Args().Get(1) == "" {
						return errors.New("dump-si-rom requires the USB port and a new output path")
					}

					return execute(ctx, options{cmd: "dump-si-rom", path: c.Args().Get(0), output: c.Args().Get(1)})
				},
			},
			{
				Name:      "verify-si-written",
				Usage:     "read-only verification of an already running BR23 loader after an interrupted stock SI postflight; no RAM reload, jump, erase/program or reset",
				ArgsUsage: "USB_PORT TARGET_UFW PRIOR_BACKUP",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "backup-sha256", Required: true, Usage: "exact SHA-256 printed for the prior verified full backup"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 3 || c.Args().Get(0) == "" || c.Args().Get(1) == "" || c.Args().Get(2) == "" {
						return errors.New("verify-si-written requires original USB port, exact target UFW, and prior full backup")
					}

					return execute(ctx, options{cmd: "verify-si-written", path: c.Args().Get(0), source: c.Args().Get(1), output: c.Args().Get(2), backupSHA: c.String("backup-sha256")})
				},
			},
			{
				Name:      "reset-si-open-loader",
				Usage:     "restart an already running verified public BR23 RAM loader (no flash access)",
				ArgsUsage: "USB_SYSFS_PORT",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 1 {
						return errors.New("reset-si-open-loader requires one USB sysfs port")
					}

					return execute(ctx, options{cmd: "reset-si-open-loader", path: c.Args().First()})
				},
			},
			{
				Name:  "enter-si-loader",
				Usage: "developer: switch the SI chip of the wired F5 to BR23 mode and leave it there; no flash access",
				Flags: []cli.Flag{&cli.BoolFlag{Name: "current-main", Usage: "allow the entry from Main 7.2.2.8, as for backup-si"}},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 0 {
						return errors.New("enter-si-loader takes no arguments")
					}

					return execute(ctx, options{cmd: "enter-si-loader", backupCurrent: c.Bool("current-main")})
				},
			},
			{
				Name:      "flash-si-open",
				Usage:     "developer: back up and write an SI chip that is already in BR23 mode, whatever firmware it holds",
				ArgsUsage: "USB_PORT LOADER IMAGE.ufw BACKUP",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "custom", Usage: "factory SI 3.6.0.5 UFW; allows an IMAGE that differs from it in the application only"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					a := c.Args().Slice()
					if len(a) != 4 || slices.Contains(a, "") {
						return errors.New("flash-si-open requires the USB port, the local pinned loader, the image and a new backup path")
					}

					if c.IsSet("custom") && c.String("custom") == "" {
						return errors.New("--custom requires the factory SI 3.6.0.5 UFW")
					}

					return execute(ctx, options{cmd: "flash-si-open", path: a[0], loader: a[1], source: a[2], output: a[3], reference: c.String("custom")})
				},
			},
			{
				Name:      "pack-si",
				Usage:     "rebuild a verified factory SI UFW offline from its application",
				ArgsUsage: "APP.bin OUTPUT.ufw",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "template", Usage: "original SI UFW supplying the vendor components (overrides embedded files)"},
					&cli.BoolFlag{Name: "custom", Usage: "developer: pack an application that is not a factory one into the 3.6.0.5 container"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.NArg() != 2 || c.Args().First() == "" || c.Args().Get(1) == "" {
						return errors.New("pack-si requires an application and a new output path")
					}

					if c.IsSet("template") && c.String("template") == "" {
						return errors.New("--template requires an original SI UFW")
					}

					return execute(ctx, options{cmd: "pack-si", path: c.Args().First(), output: c.Args().Get(1), source: c.String("template"), custom: c.Bool("custom")})
				},
			},
			{
				Name:      "verify",
				Usage:     "check an image offline",
				ArgsUsage: "[main|rf|dongle|si] IMAGE",
				Action: func(ctx context.Context, c *cli.Command) error {
					o := options{cmd: "verify"}
					args := c.Args().Slice()

					if len(args) == 1 {
						args = []string{"", args[0]}
					}

					if err := o.setImage(args, true); err != nil {
						return err
					}

					return execute(ctx, o)
				},
			},
			{
				Name:      "flash",
				Usage:     "write an image to the connected device",
				ArgsUsage: "main|rf|dongle|si IMAGE",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "dry-run", Usage: "read device information without entering update mode"},
					&cli.StringFlag{Name: "loader", Usage: "local pinned BR23 RAM loader (SI only)"},
					&cli.StringFlag{Name: "source", Usage: "optional exact original SI UFW for additional check (SI only)"},
					&cli.BoolFlag{Name: "compatible-lighting-source", Usage: "explicitly allow validated stock SI 3.6.0.5 lighting-only palette changes; requires stock --source and stock 3.5.1.8 or 3.6.0.5 target (SI only)"},
					&cli.StringFlag{Name: "backup", Usage: "new private SI full-flash backup path (SI only)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					o := options{cmd: "flash", dry: c.Bool("dry-run"), compatibleLightingSource: c.Bool("compatible-lighting-source")}

					o.loader, o.source, o.output = c.String("loader"), c.String("source"), c.String("backup")
					if err := o.setImage(c.Args().Slice(), false); err != nil {
						return err
					}

					if o.target != firmware.SI && (o.loader != "" || o.source != "" || o.output != "" || o.compatibleLightingSource) {
						return errors.New("SI flags are only valid for target si")
					}

					return execute(ctx, o)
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
		},
	}
}

// setImage takes the target and the image path. An empty target means that
// it should be detected from the image.
func (o *options) setImage(args []string, detect bool) error {
	if len(args) != 2 || args[1] == "" {
		return fmt.Errorf("%s needs a target (main, rf, dongle or si) and one image file", o.cmd)
	}

	o.target, o.path = firmware.Target(args[0]), args[1]
	switch o.target {
	case firmware.Main, firmware.RF, firmware.Dongle, firmware.SI:
		return nil
	case "":
		if detect {
			return nil
		}
	}

	return errors.New("target must be main, rf, dongle or si")
}

func execute(ctx context.Context, o options) error {
	if o.cmd == "pack-si" {
		return packSI(o)
	}

	if o.cmd == "backup-si" {
		ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer cancel()

		return si.Backup(ctx, o.loader, o.output, o.backupCurrent)
	}

	if o.cmd == "verify-si-written" {
		ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer cancel()

		return si.VerifyWritten(ctx, o.path, o.source, o.output, o.backupSHA)
	}

	if o.cmd == "enter-si-loader" {
		ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer cancel()

		return si.EnterLoader(ctx, o.backupCurrent)
	}

	if o.cmd == "flash-si-open" {
		ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer cancel()

		return si.FlashOpen(ctx, si.OpenOptions{
			Location:  o.path,
			Loader:    o.loader,
			Target:    o.source,
			Reference: o.reference,
			Backup:    o.output,
			Confirm:   confirm,
		})
	}

	if o.cmd == "reset-si-open-loader" {
		return si.ResetLoader(ctx, o.path)
	}

	if o.cmd == "dump-si-rom" {
		return si.DumpROM(ctx, o.path, o.output)
	}

	if o.cmd == "dump-si-open" {
		return si.Dump(ctx, o.path, o.loader, o.output)
	}

	if o.cmd == "probe-si-ram" {
		return si.ProbeRAM(ctx, o.path)
	}

	if o.cmd == "inspect-si-loader" {
		return si.ProbeLoader(ctx, o.path)
	}

	if o.cmd == "inspect" {
		return update.Run(ctx, nil, update.Options{})
	}

	if o.cmd == "dump" {
		return update.Dump(ctx, update.DumpOptions{Path: o.path, Start: o.start, Size: o.size})
	}

	img, err := firmware.Read(o.path)
	if err != nil {
		return err
	}

	if o.target != "" && img.Target != o.target {
		return fmt.Errorf("image is for %s, requested %s", img.Target, o.target)
	}

	fmt.Printf("Image: %s, %d bytes, CRC %08x", img.Target, len(img.Data), img.CRC)

	if img.Target == firmware.SI {
		fmt.Printf(", factory SI %s (flash payload CRC)", firmware.FormatVersion(firmware.SIVersion(img)))
	} else if img.Target != firmware.Main {
		fmt.Printf(", %d HID reports", len(device.Reports(img.Data)))
	}

	fmt.Printf("\nSHA-256: %x\n", img.Digest)

	if img.Target == firmware.SI && firmware.SIVersion(img) == firmware.SI3605 {
		plan, err := si.BuildPlan(img)
		if err != nil {
			return err
		}

		fmt.Printf("Verified offline factory SI payload and %d planned operations.\n", len(plan))
	}

	if o.cmd == "verify" {
		return nil
	}

	if img.Target == firmware.SI && !o.dry {
		return si.Update(ctx, si.UpdateOptions{
			Loader:                   o.loader,
			Source:                   o.source,
			Target:                   o.path,
			Backup:                   o.output,
			CompatibleLightingSource: o.compatibleLightingSource,
			Confirm:                  confirm,
		})
	}

	return update.Run(ctx, img, update.Options{
		Write:                      o.cmd == "flash" && !o.dry,
		Confirm:                    confirm,
		SICompatibleLightingSource: o.compatibleLightingSource,
		Source:                     o.source,
	})
}

func main() {
	if err := newCommand(execute).Run(context.Background(), os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "flydigi-vader-5-pro-flasher:", err)
		os.Exit(1)
	}
}
