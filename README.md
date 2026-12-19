# flydigi-vader-5-pro-flasher

[![CI](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/actions/workflows/ci.yml/badge.svg)](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/savely-krasovsky/flydigi-vader-5-pro-flasher)](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/releases/latest)

Experimental command-line updater for the two Telink B80 chips of the Flydigi
Vader 5 Pro (F5): the radio processor inside the controller and the USB
receiver. It writes local `.bin` images, including custom builds that keep the
factory version number.

> [!TIP]
> Looking for firmware to flash? See
> [flydigi-vader-5-pro-fw](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw),
> open firmware for both chips, with notes on the update protocol and recovery.

The main processor of the controller is not supported. Neither is recovery from
a failed flash. This project is not affiliated with Flydigi, and no firmware
files are bundled.

> [!WARNING]
> **Actual USB flashing has only been simulated. A bad image or an interrupted
> update can leave the device unusable.** Use at your own risk.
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
```

Then reload the rules and reconnect the device:

```sh
sudo udevadm control --reload-rules
```

### macOS

If macOS blocks the downloaded binary, remove the quarantine attribute with
`xattr -d com.apple.quarantine flydigi-vader-5-pro-flasher`. If opening the device is denied, allow
the terminal in Privacy & Security > Input Monitoring.

## Usage

```text
flydigi-vader-5-pro-flasher inspect
flydigi-vader-5-pro-flasher verify [rf|dongle] IMAGE.bin
flydigi-vader-5-pro-flasher flash [--dry-run] rf IMAGE.bin
flydigi-vader-5-pro-flasher flash [--dry-run] dongle IMAGE.bin
flydigi-vader-5-pro-flasher --version
```

`flydigi-vader-5-pro-flasher completion bash|zsh|fish|pwsh` prints a shell completion script.

Connect exactly one USB device:

| Target | Chip | Connect |
| --- | --- | --- |
| `rf` | Radio processor inside the controller | Controller over a data cable, receiver unplugged |
| `dongle` | USB receiver | Receiver, with the controller awake and paired over 2.4 GHz |

### 1. Check the image and the device

```sh
./flydigi-vader-5-pro-flasher verify rf F5-RF-dev.bin
./flydigi-vader-5-pro-flasher inspect
./flydigi-vader-5-pro-flasher flash --dry-run rf F5-RF-dev.bin
```

For the receiver, use `dongle` and its own file.

`verify` works offline and detects the target when it is omitted. It checks the
boot header, length, CRC, space before persistent settings and USB descriptors.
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

If the CRC of the active image already matches, the update is skipped.

If an update stops with an error, keep the message and the power connected, and
do not retry blindly.

## How an update works

The updater rechecks the device before writing. It sends the RF mode command
only for the wired radio. The receiver takes OTA reports directly. A bad or
missing acknowledgement stops the transfer without a retry.

On success it waits up to 45 seconds for the same port, board identity, Main
version and expected stored CRC. This checks the reported CRC without reading
back all flash.

## Development

```sh
golangci-lint run
go test ./...
go build -trimpath .
```

Tests use simulated HID devices. Set `VADER5_RF_1048` and
`VADER5_DONGLE_0485` to local factory image paths to include both reference
streams in `go test -count=1 ./...`.

Device access uses [telesma-app/hid](https://github.com/telesma-app/hid) and the
HID driver of the system, without cgo.

Pushing a `v*` tag runs [GoReleaser](https://goreleaser.com) and publishes the
release. To try the packaging locally, run
`goreleaser release --snapshot --clean`.

## Credits

- [vader5-linux-updater](https://github.com/Deneby67/vader5-linux-updater), the
  Linux updater that inspired this tool and served as a protocol reference.
- The [F5 device-side implementation](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/blob/2942c6c358925f026f96cefe910e1e7960a22372/common/update.c)
  of the update protocol.

## License

[MIT](LICENSE)
