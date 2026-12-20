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
> **Only the Main update and the flash dump have been run on a real
> controller, on Windows. Updates of the radio chip and the receiver have only
> been simulated. A bad image or an interrupted update can leave the device
> unusable.** Use at your own risk.
>
> Device queries have been tried on Windows only. Linux and macOS support has
> not been tested with a real controller yet. Start with `inspect` there.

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
Main 7.1.x images and images for other Flydigi controllers are rejected.
It cannot establish that the code will boot, so use a trusted build and check
its SHA-256 independently.

`inspect` and `--dry-run` query the controller identity, versions and stored
image CRC without entering update mode. These queries worked on a wired F5
running a custom 1.0.4.8 build and a stock 0.4.8.5 receiver with Main 7.2.2.8.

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
bad or missing acknowledgement stops the transfer without a retry.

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

## Development

```sh
golangci-lint run
go test ./...
go build -trimpath .
```

Tests use simulated HID devices. Set `VADER5_RF_1048` and
`VADER5_DONGLE_0485` to local factory image paths to include both reference
streams in `go test -count=1 ./...`, and `VADER5_MAIN_7228` for the Main image.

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
