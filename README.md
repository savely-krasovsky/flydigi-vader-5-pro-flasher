# flydigi-vader-5-pro-flasher

[![CI](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/actions/workflows/ci.yml/badge.svg)](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/savely-krasovsky/flydigi-vader-5-pro-flasher)](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/releases/latest)

Experimental command-line updater for the Flydigi Vader 5 Pro (F5). It updates
the MH2113 main processor and the Telink B80 radio processor inside the
controller, and the Telink B80 chip of the USB receiver. It writes local `.bin`
images, including custom builds that keep the factory version number.

> [!TIP]
> Looking for firmware to flash? See
> [flydigi-vader-5-pro-fw](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw),
> open firmware for both Telink chips, with notes on the update protocol and recovery.

Recovery from a failed flash is not supported. This project is not affiliated with Flydigi, and no firmware
files are bundled.

> [!WARNING]
> **A bad image or an interrupted update can leave the device unusable.**
> Main updates and flash dumps have been tested on Windows. The wired Main
> downgrade and upgrade below were tested on Linux. Treat radio and receiver
> updates and macOS support as experimental.

## Install

Download the archive for Windows, Linux or macOS from the
[latest release](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/releases/latest)
and unpack it. The binaries are not signed. The `SHA256SUMS` file of the release
lists the archive checksums.

Or build it with Go 1.27.3 or later:

```sh
go install github.com/savely-krasovsky/flydigi-vader-5-pro-flasher@latest
```

### Linux

Access to `/dev/hidraw*` needs root or a udev rule. Save this as
`/etc/udev/rules.d/70-vader5-flasher.rules`:

```text
KERNEL=="hidraw*", ATTRS{idVendor}=="37d7", ATTRS{idProduct}=="2401", TAG+="uaccess"
SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ATTR{idVendor}=="37d7", ATTR{idProduct}=="2401", TAG+="uaccess"
SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ATTR{idVendor}=="0483", ATTR{idProduct}=="5720", TAG+="uaccess"
```

The last two lines are needed only for `main`. Its loader is not available
through hidraw.

Then reload the rules and reconnect the device:

```sh
sudo udevadm control --reload-rules
```

### macOS

If macOS blocks the downloaded binary, remove the quarantine attribute with
`xattr -d com.apple.quarantine flydigi-vader-5-pro-flasher`. If opening the device is denied, allow
the terminal in Privacy & Security > Input Monitoring.

Updating `main` is not supported on macOS.

## Usage

```text
flydigi-vader-5-pro-flasher inspect
flydigi-vader-5-pro-flasher verify [main|rf|dongle] IMAGE.bin
flydigi-vader-5-pro-flasher flash [--dry-run] main IMAGE.bin
flydigi-vader-5-pro-flasher flash [--dry-run] rf IMAGE.bin
flydigi-vader-5-pro-flasher flash [--dry-run] dongle IMAGE.bin
flydigi-vader-5-pro-flasher dump [--start ADDR] [--size BYTES] FILE.bin
flydigi-vader-5-pro-flasher --version
```

`flydigi-vader-5-pro-flasher completion bash|zsh|fish|pwsh` prints a shell completion script.

Connect exactly one USB device:

| Target | Chip | Connect |
| --- | --- | --- |
| `main` | Main processor inside the controller | Controller over a data cable, receiver unplugged |
| `rf` | Radio processor inside the controller | Controller over a data cable, receiver unplugged |
| `dongle` | USB receiver | Receiver, with the controller awake and paired over 2.4 GHz |

### Before you flash

The two supported factory firmware sets are:

| Factory set | Main | RF | Dongle | Connection byte, cable / receiver |
| --- | --- | --- | --- | --- |
| Legacy | `7.1.5.4` | `1.0.2.6` | `0.4.6.7` | `1` / `2` |
| Current | `7.2.2.8` | `1.0.4.8` | `0.4.8.5` | `0` / `1` |

The updater accepts both connection-mode sets and verifies the type `130`
device, the receiver chip nibble and the board identity. Receiver 0.4.6.7 may
insert its two version bytes after Main has calculated the information reply
checksum. For command 0x01 on the verified receiver interface only, the updater
also accepts the checksum calculated with those two bytes zeroed, for Main
7.1.5.4 and 7.2.2.8. All other replies require the standard checksum. The official `7.1.5.4` Main image is
recognized offline by its pinned SHA-256; arbitrary `7.1.x` images are still
rejected.

Prepare the device and choose the images in this order:

1. Connect only one `37D7:2401` device. Close Steam, games, Flydigi software,
   padctl and browser tabs that use the controller.
2. Verify each image against a trusted source before use.
3. Before moving from Main 7.1.5.4 to 7.2.2.8, check SI (the companion board)
   and RF with `inspect`. Current Main images require SI 3.6.0.5 or later
   and RF 1.0.4.8 or later. If needed, use the factory updater for SI first.
   This tool cannot update SI. Update RF before Main. Update the receiver
   separately with the controller paired and the cable unplugged.
4. Match the image to the chip: `F5-Main.bin` -> `main` (MH2113 Main),
   `F5-RF.bin` -> `rf` (Telink B80 radio), `F5-Dongle.bin` -> `dongle` (Telink
   B80 receiver). Factory files map to the same chips. The Telink chips do not
   check which image they receive, so the target check in `verify` matters.
5. Run these read-only checks before writing anything:

   ```sh
   ./flydigi-vader-5-pro-flasher verify rf F5-RF.bin
   ./flydigi-vader-5-pro-flasher inspect
   ./flydigi-vader-5-pro-flasher flash --dry-run rf F5-RF.bin
   ./flydigi-vader-5-pro-flasher verify main F5-Main.bin
   ./flydigi-vader-5-pro-flasher flash --dry-run main F5-Main.bin
   ```

Only `verify`, `inspect` and `flash --dry-run` are safe before you have read the
plan. This fork's Linux hardware path has not been run on a real controller.

### 1. Check the image and the device

```sh
./flydigi-vader-5-pro-flasher verify rf F5-RF-dev.bin
./flydigi-vader-5-pro-flasher inspect
./flydigi-vader-5-pro-flasher flash --dry-run rf F5-RF-dev.bin
```

For the other chips, use `main` or `dongle` and their own files.

`verify` works offline and detects the target when it is omitted. It checks the
boot header, length, CRC, space before persistent settings and USB descriptors.
A Main image has no length or CRC of its own. There the check covers the vector
table, the size, an F5 settings key and the USB loader needed for later updates.
The official factory Main `7.1.5.4` image is accepted by its pinned SHA-256;
other Main 7.1.x images and images for other Flydigi controllers are rejected.
It cannot establish that the code will boot, so use a trusted build and check
its SHA-256 independently.

`inspect` and `--dry-run` query the controller identity, versions and stored
image CRC without entering update mode. These queries worked on a wired F5
running a custom 1.0.4.8 build and a stock 0.4.8.5 receiver with Main 7.2.2.8.

On Linux, a wired F5 ran the following Main-only cycle with SI 3.6.0.5 and RF
1.0.4.8 unchanged. The older RF and receiver combination in the table has
only simulated coverage here.

1. Custom 7.2.2.8 to factory 7.1.5.4 (SHA-256
   `3b81a4ad188da14afd97384dae24f5bbd1e1434468a850ec5555eaf1fa3c637d`).
2. Factory 7.1.5.4 to factory 7.2.2.8.
3. Factory 7.2.2.8 back to the original custom build.

Use `flash --dry-run main FILE` before each step and `inspect` after restart.
A Main downgrade does not roll back SI, RF, the receiver or user settings.

### 2. Write the image

1. Close Steam, games, Flydigi software and browser tabs using the device.
2. Keep power and USB stable.
3. Run the same command without `--dry-run` and type the exact confirmation
   shown in the console. Nothing is written before that.

If the CRC of the active radio or receiver image already matches, the update is
skipped. The controller does not report a CRC for Main, so that image is always
written.

When updating both chips of the controller, start with `rf`. Factory Main
7.2.2.8 was released together with RF 1.0.4.8.

If an update stops with an error, keep the message and the power connected, and
do not retry blindly.

### Save the Main flash

```sh
./flydigi-vader-5-pro-flasher dump boot.bin
./flydigi-vader-5-pro-flasher dump --start 0x080e0000 --size 0x20000 settings.bin
```

`dump` switches Main to its USB loader and reads flash through it. Without
options it saves the boot code and both activation records
(`0x08000000`-`0x08004fff`), which no update file contains. The range must lie
inside the 1 MiB of flash, and an existing file is not overwritten.

The loader gets no report that writes or erases. The controller restarts when
the read is done. Update mode ends by itself after two minutes, so a range that
takes longer has to be read in parts.

## How an update works

The updater rechecks the device before writing. The receiver takes OTA reports
directly. The wired radio and Main are first switched to their update mode. A
bad or missing acknowledgement stops the transfer without a retry, with one
documented legacy exception described under Main below.

On success it waits up to 45 seconds for the same port, board identity, Main
version and expected stored CRC. This checks the reported CRC without reading
back all flash.

### Main

Main contains its own USB loader (`0483:5720`, "MH Offline Downloader"). It
appears on the same port and writes the image to a spare flash slot, so the
running firmware stays in place. The updater reads the whole slot back, and only
then stores the CRC and length that tell the boot code to install it.

The loader leaves update mode by itself after 120 seconds. If an update stops
with "not activated", keep the cable connected, wait for the controller to
restart and run `inspect`.

After the restart the updater checks the port, board identity and radio image
and prints the new Main version. It cannot confirm that a custom build with an
unchanged version number is the one running.

On Linux the old USB connection can get stuck during the switch. The updater
then resets that port once.

Factory Main `7.1.5.4` can drop its normal USB device after accepting command
`0x1F` (Main update mode) before sending the acknowledgement. Only for that
firmware during a Main update the updater treats a missing reply as a
possible switch, closes normal handles and waits for the loader on the same USB
port. The loader is still opened only after all `0483:5720` descriptors match,
a received rejection is still terminal, Main `7.2.2.8` still requires the
acknowledgement, and the restart still has to report the same USB port and
board identity. For `dump`, this fallback applies to Main versions below 7.2.0.0.

Factory Main `7.1.5.4` also answers `0x1F` (both Main and radio update modes)
by returning the unchanged request frame with its recomputed checksum:
`5a a5 1f 03 <component> 00... checksum` instead of the usual
`5a a5 1f 01 00 00... checksum`. For legacy Main only, the updater accepts that
exact echo after verifying the header, request length, component, zero tail and
checksum. Any other malformed reply is still rejected, a received rejection is
still terminal, and the RF switch still requires an answer.

## Development

```sh
golangci-lint run
go test ./...
go build -trimpath .
```

Tests use simulated HID devices. Set `VADER5_RF_1048` and
`VADER5_DONGLE_0485` to local factory image paths to include both reference
streams in `go test -count=1 ./...`, and `VADER5_MAIN_7228` and
`VADER5_MAIN_7154` for the current and legacy Main images.

Build Linux binaries:

```sh
GOOS=linux GOARCH=amd64 go build -trimpath -o dist/flydigi-vader-5-pro-flasher_linux_amd64 .
GOOS=linux GOARCH=arm64 go build -trimpath -o dist/flydigi-vader-5-pro-flasher_linux_arm64 .
```

Device access uses [telesma-app/hid](https://github.com/telesma-app/hid) and the
HID driver of the system, without cgo.

Pushing a `v*` tag runs [GoReleaser](https://goreleaser.com) and publishes the
release. To try the packaging locally, run
`goreleaser release --snapshot --clean`.

## Credits

- [vader5-linux-updater](https://github.com/Deneby67/vader5-linux-updater), the
  Linux updater that inspired this tool and served as a protocol reference,
  including the Main loader.
- The [F5 device-side implementation](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/blob/2942c6c358925f026f96cefe910e1e7960a22372/common/update.c)
  of the update protocol.

## License

[MIT](LICENSE)
