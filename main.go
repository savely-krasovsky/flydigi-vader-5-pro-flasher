// Command flydigi-vader-5-pro-flasher inspects and updates the two Telink chips of a Vader 5 Pro F5.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/urfave/cli/v3"
)

const description = `Only the selected Telink chip is updated. Main MCU updates are unsupported.

Targets:
  rf      radio processor of the controller, connected with a data cable
  dongle  USB receiver, connected alone with the controller paired`

type options struct {
	cmd    string
	target target
	path   string
	dry    bool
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
				Name:      "verify",
				Usage:     "check an image offline",
				ArgsUsage: "[rf|dongle] IMAGE.bin",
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
				ArgsUsage: "rf|dongle IMAGE.bin",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "dry-run", Usage: "read device information without entering update mode"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					o := options{cmd: "flash", dry: c.Bool("dry-run")}
					if err := o.setImage(c.Args().Slice(), false); err != nil {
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
		return fmt.Errorf("%s needs a target (rf or dongle) and one image file", o.cmd)
	}

	o.target, o.path = target(args[0]), args[1]
	if o.target == rf || o.target == dongle || detect && o.target == "" {
		return nil
	}

	return errors.New("target must be rf or dongle")
}

func execute(ctx context.Context, o options) error {
	if o.cmd == "inspect" {
		return runConnected(ctx, o, nil)
	}

	img, err := readImage(o.path)
	if err != nil {
		return err
	}

	if o.target != "" && img.target != o.target {
		return fmt.Errorf("image is for %s, requested %s", img.target, o.target)
	}

	fmt.Printf("Image: %s, %d bytes, CRC %08x, %d HID reports\nSHA-256: %x\n", img.target, len(img.data), img.crc, len(reports(img.data)), img.digest)

	if o.cmd == "verify" {
		return nil
	}

	return runConnected(ctx, o, img)
}

func main() {
	if err := newCommand(execute).Run(context.Background(), os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "flydigi-vader-5-pro-flasher:", err)
		os.Exit(1)
	}
}
