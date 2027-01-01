# SI updates

**English** | [Русский](si.ru.md)

SI is the companion JieLi chip of the controller. Its update is experimental and
works on Windows and Linux only. Flydigi's own software can update it too.

## What is supported

- Factory SI 3.5.1.8 to 3.6.0.5 and back, with Main 7.1.5.4 and RF 1.0.4.8.
  The physical 3.5.1.8 source check also accepts one exact observed factory
  marker variant; its code and layout match the reference. All other unknown
  markers remain refused.
- SI 3.5.1.7 → factory 3.6.0.5 only with the same Main/RF prerequisites.
  This source-only path recognizes one exact 233472-byte physical payload
  and marker from two matching full reads. Unknown 3.5.1.7 variants still
  fail before erase/program, after the backup. No source container or
  downgrade to 3.5.1.7 is supported.
- Nothing else: other versions are refused, and custom SI images too, except by the
  [developer commands](#custom-si-images).

SI updates were tested on real controllers, here and in the first implementation
in Vader5 Control 2.2.2. Mistakes are still possible, so keep the backup the tool
saves.

## You need

- The original SI file, for example `si_chip_V3605.ufw`.
- `br23loader.bin` from
  [jl-uboot-tool](https://github.com/kagaimiq/jl-uboot-tool/tree/main/data/loaderblobs/usb).
  It runs in the RAM of the chip. Only one exact version is accepted.
- An administrator terminal on Windows, root on Linux.
- On Linux, a USB bus with only the controller and the hubs it is connected through.
  If the update does not start, try a port of another USB controller.

## Update

```sh
flydigi-vader-5-pro-flasher verify si si_chip_V3605.ufw
flydigi-vader-5-pro-flasher flash --dry-run si si_chip_V3605.ufw
flydigi-vader-5-pro-flasher flash --loader br23loader.bin --backup si-before.bin si si_chip_V3605.ufw
```

1. The chip restarts as a USB disk (BR23). The tool accepts only the disk at the
   port of the controller.
2. All 512 KiB are read twice and saved to the backup file. The installed firmware
   must be the exact factory one.
3. After your confirmation the flash is compared with the backup once more, then
   written. Every erase and write is read back.
4. The whole flash is compared again, including the part that must not change.
5. The controller restarts, and its port, board and versions are checked.

`--source OLD.ufw` also checks the factory file of the installed version.

**If it fails after writing has started, keep the cable connected and do not
retry.** Writes are never repeated automatically. If it stops before that, the
controller is restarted only when the tool can prove that nothing has changed.

## Backup only

```sh
flydigi-vader-5-pro-flasher backup-si br23loader.bin si-before.bin
```

This reads the flash twice, saves it and restarts the controller. It writes nothing
to the flash and never overwrites a file. The folder must support hard links, as
NTFS does.

It needs RF 1.0.4.8 and Main 7.1.5.4 with SI 3.5.1.7, 3.5.1.8 or 3.6.0.5. An unknown SI image
can be saved, but not updated.

`--current-main` also allows Main 7.2.2.8 with SI 3.6.0.5. That was tested only with
a custom Main build on Linux, and the version number cannot show which build is
installed. Factory Main and backups on Windows have not been tested.

## Check an interrupted update

```sh
flydigi-vader-5-pro-flasher verify-si-written --backup-sha256 SHA USB_PORT NEW.ufw BACKUP.bin
```

If the update was interrupted after writing and the loader still runs, this compares
the flash with the new image and the backup. It writes and restarts nothing. `SHA`
is the checksum printed with the backup, `USB_PORT` the port shown by `inspect`.

## Changed lighting colors

An SI 3.6.0.5 whose only change is the color of the waiting and startup lighting
can be returned to factory 3.6.0.5 or 3.5.1.8. Add
`--compatible-lighting-source --source` with the original 3.6.0.5 file.

Only 198 color bytes and the checksums over them may differ. The boot code, program,
layout, factory marker and everything else must match the factory image, and the
settings area is kept as it is. A valid checksum alone does not make another image
compatible, so all other changes are refused.

If the firmware is already the factory one, the tool saves the backup and restarts
the controller without writing.

## Custom SI images

For developing SI firmware. A custom image is the factory 3.6.0.5 container with
another application: the boot code, the directory layout and every other file must be
the factory's. `verify` and `flash` refuse it.

```sh
flydigi-vader-5-pro-flasher pack-si --custom --template si_chip_V3605.ufw si.bin si-custom.ufw
flydigi-vader-5-pro-flasher enter-si-loader
flydigi-vader-5-pro-flasher flash-si-open --custom si_chip_V3605.ufw USB_PORT br23loader.bin si-custom.ufw si-before.bin
flydigi-vader-5-pro-flasher reset-si-open-loader USB_PORT
```

`enter-si-loader` switches the chip to BR23 mode, prints the port and leaves the chip
there. `flash-si-open` works on a chip in that mode. It saves the flash whatever it
holds, asks for the phrase, writes and compares. Without `--custom` it takes a factory
file, which is the way back.

## Manual steps for developers

`inspect-si-loader`, `probe-si-ram`, `dump-si-open`, `dump-si-rom` and
`reset-si-open-loader` work with a chip that is already in BR23 mode. None of them
writes to the flash. `dump-si-rom USB_PORT OUTPUT` saves the mask ROM of the chip and
works only before a loader is started. The UFW
format is described in
[jl-misctools](https://github.com/kagaimiq/jl-misctools) and the
[JieLi format notes](https://kagaimiq.github.io/jielie/datafmt/newfw.html).

## Rebuild a factory UFW offline

`pack-si` accepts the exact 3.5.1.8 or 3.6.0.5 application. For 3.6.0.5 use
`si/out/sdk/layout.bin` from [`si-reconstruction-v1`](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/tree/si-reconstruction-v1/si).
The tool checks the final factory SHA-256 before creating a new file.

```sh
flydigi-vader-5-pro-flasher pack-si --template si_chip_V3605.ufw layout.bin out.ufw
```

To embed the vendor components locally, run these commands from the flasher
repository. Supply one or both factory UFWs to the first command.

```sh
go run ./tools/siembed si_chip_V3605.ufw
go build -tags siembed .
./flydigi-vader-5-pro-flasher pack-si layout.bin out.ufw
```

The local build includes the files in `siassets/` needed for packing.
Release builds omit them. The USB loader is only needed for device operations.
