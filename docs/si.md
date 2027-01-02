# SI updates

**English** | [Русский](si.ru.md)

SI is the companion JieLi chip of the controller: it runs Bluetooth and the Switch
mode and sits on the display board.
Its update is experimental and works on Windows and Linux only. Flydigi's own
software can update it too.

> [!WARNING]
> The running SI firmware is what lets the flasher in. **An SI image that does not
> start cannot be replaced over USB**, and a write that is cut off can leave one.
> Do not unplug the cable or close the terminal while SI is written.

## What you can write

| File | Over what |
| --- | --- |
| Factory `si_chip_V3605.ufw` | Factory 3.5.1.7 or 3.5.1.8, and 3.6.0.5 with any application |
| Factory `si_chip_V3518.ufw` | Factory 3.6.0.5, also with another application |
| A custom application, such as `F5-SI.bin` | Factory 3.6.0.5, also with another application |

The flasher reads the flash of the chip first and refuses anything else. A custom
application replaces only the application of factory 3.6.0.5: the boot code and
every other file in the chip stay the factory's, so no factory file is needed to
write it. Of 3.5.1.7 and 3.5.1.8 only the exact images seen on controllers are
accepted, and there is no way back to 3.5.1.7.

SI updates were tested on real controllers, here and in the first implementation
in Vader5 Control 2.2.2.

## You need

- The controller on a data cable, without the receiver, with radio 1.0.4.8 and
  Main 7.1.5.4 or 7.2.2.8.
- An administrator terminal on Windows, root on Linux.
- On Linux, a USB bus with only the controller and the hubs it is connected through.
  If the update does not start, try a port of another USB controller.
- The factory files come from Flydigi Space Station, folder
  `app/firmware/bin/controller/f5/`: `5.0/si_chip_V3605.ufw` and
  `4.0/si_chip_V3518.ufw`. Keep `si_chip_V3605.ufw` at hand before you write a
  custom application.

## Write an image

```sh
flydigi-vader-5-pro-flasher flash F5-SI.bin
```

The same command writes a factory file, which is also the way back from a custom
application:

```sh
flydigi-vader-5-pro-flasher flash si_chip_V3605.ufw
```

1. The image and the controller are checked, and you type the phrase. Nothing has
   happened before that.
2. The chip restarts as a USB disk, its loader mode. All 512 KiB of its flash are
   read twice and saved to `si-backup-DATE-TIME.bin` in the current folder;
   `--backup FILE` names another file.
3. The image is written. Every erase and write is read back, then the whole flash
   is compared, including the part that must not change.
4. The firmware of the chip is started and the controller is awaited for a minute.

`flash --dry-run FILE` does only the checks of step 1, and `verify FILE`
checks the file without a controller.

A flash that already holds the image is left alone. The backup is saved either
way.

## Backup only

```sh
flydigi-vader-5-pro-flasher backup si
```

This saves the flash, whatever it holds, and starts the firmware again. It writes
nothing to the flash and never overwrites a file. `backup si FILE` names the file.
The folder must support hard links, as NTFS does.

## If something goes wrong

| What you see | What to do |
| --- | --- |
| `SI needs an elevated process` | Open the terminal as administrator and run the command again |
| `SI access was tested with RF 1.0.4.8` | Update the radio first: `flash` with the radio image |
| `did not enter loader mode` | Nothing was written. The controller restarts by itself within two minutes. Run `inspect`, then try again |
| `the controller did not come back within a minute`, the light strip blinks yellow, or `inspect` says `got mode 1` | Move the mode switch on the back to another position and back, then run `inspect` |
| `the SI chip is still in loader mode` | Nothing was written. Run the same command again, or `si restart` to start the firmware as it is |
| `no controller answers, but its SI chip is in loader mode` | The same: run `flash FILE` again or `si restart` |
| `the flash holds ... which ... does not replace` | Nothing was written and the controller is back. Write factory 3.6.0.5 first |
| `the flash may be partly written` or `could not be verified` | Keep the cable connected and do not retry. Save the message and the backup, and [open an issue](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/issues) |

After a custom application the controller may work while `inspect` shows SI
0.0.0.0. Then the application does not start. It cannot be replaced over USB:
the chip has to be programmed directly.

## Commands for developers

These work on a chip that is in loader mode. None of them takes a USB port: the
only such chip is used.

| Command | What it does |
| --- | --- |
| `si restart` | Starts the firmware of a chip that was left in loader mode |
| `si verify-written IMAGE BACKUP` | After an interrupted write: compares the flash with the image and with the backup saved before it. Writes and restarts nothing |
| `si loader-info` | Checks that the chip answers |
| `si probe-ram` | Writes, reads back and restores one block of RAM |
| `si dump-rom FILE` | Saves the mask ROM. Works only before the loader is started |
| `si pack APP.bin OUT.ufw` | Rebuilds a factory UFW offline, see below |

The loader that runs in the RAM of the chip is `br23loader.bin` of
[jl-uboot-tool](https://github.com/kagaimiq/jl-uboot-tool/tree/main/data/loaderblobs/usb),
built into the flasher. The UFW format is described in
[jl-misctools](https://github.com/kagaimiq/jl-misctools) and the
[JieLi format notes](https://kagaimiq.github.io/jielie/datafmt/newfw.html).

## Rebuild a factory UFW offline

`si pack` accepts the exact 3.5.1.8 or 3.6.0.5 application. For 3.6.0.5 use
`si/out/sdk/layout.bin` from [`si-reconstruction-v1`](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/tree/si-reconstruction-v1/si).
The tool checks the final factory SHA-256 before creating a new file.

```sh
flydigi-vader-5-pro-flasher si pack --template si_chip_V3605.ufw layout.bin out.ufw
```

To embed the vendor components locally, run these commands from the flasher
repository. Supply one or both factory UFWs to the first command.

```sh
go run ./tools/siembed si_chip_V3605.ufw
go build -tags siembed .
./flydigi-vader-5-pro-flasher si pack layout.bin out.ufw
```

The local build includes the files in `siassets/` needed for packing.
Release builds omit them.
