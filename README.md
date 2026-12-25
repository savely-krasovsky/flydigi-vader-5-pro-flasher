# flydigi-vader-5-pro-flasher

[![CI](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/actions/workflows/ci.yml/badge.svg)](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/savely-krasovsky/flydigi-vader-5-pro-flasher)](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/releases/latest)

Experimental command-line updater for the Flydigi Vader 5 Pro (F5). It updates
the MH2113 main processor and the Telink B80 radio processor inside the
controller, and the Telink B80 chip of the USB receiver. Experimental native JieLi SI
updates are available on Linux and Windows (see below). It writes local `.bin`
images, including custom builds that keep the factory version number.

> [!TIP]
> Looking for firmware to flash? See
> [flydigi-vader-5-pro-fw](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw),
> open firmware for both Telink chips, with notes on the update protocol and recovery.

Recovery from a failed flash is not supported. This project is not affiliated with Flydigi, and no firmware
files are bundled.

> [!WARNING]
> **A bad image or an interrupted update can leave the device unusable.**
> Main updates have been run on a real controller on Windows and Linux, flash
> dumps on Windows only. Updates of the radio chip and the receiver have only
> been simulated, and macOS has not been tried. Use at your own risk.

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
flydigi-vader-5-pro-flasher verify [main|rf|dongle|si] IMAGE
flydigi-vader-5-pro-flasher flash [--dry-run] main IMAGE.bin
flydigi-vader-5-pro-flasher flash [--dry-run] rf IMAGE.bin
flydigi-vader-5-pro-flasher flash [--dry-run] dongle IMAGE.bin
flydigi-vader-5-pro-flasher flash --loader LOADER --backup BACKUP.bin si NEW.ufw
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

### Experimental SI support

With Main 7.1.5.4 and RF 1.0.4.8, the native path accepts exact factory
SI 3.5.1.8 and 3.6.0.5 updates in both directions. The implementation in
Vader5 Control 2.2.2 (`3fc721e`) was exercised on Linux and Windows; the
first-batch owner independently verified a full read and 3.5.1.8 → 3.6.0.5
update on Linux. Both observed SPI NOR identities (`0xCD7013`, `0xCD7113`)
are accepted, with the same flash type, geometry and loader checks.
Not every controller revision and transition has been tested. The rebase
on the upstream review changes has been checked offline, not reflashed.
macOS does not support SI.

Use the exact original target UFW and the pinned `br23loader.bin` from the
[public jl-uboot-tool repository](https://github.com/kagaimiq/jl-uboot-tool/tree/main/data/loaderblobs/usb).
The RAM loader is supplied separately; the Go program neither loads nor
executes a vendor DLL. No firmware, recovery dump, vendor keys or DLLs
are included. `--source OLD.ufw` optionally validates the factory source
container; the device readback must still match its pinned physical digest.
Arbitrary SI builds and other versions are refused. A narrow, explicit
[lighting-only source compatibility check](SI-COMPATIBILITY.md) can restore
exact stock without accepting altered executable code.

```sh
flydigi-vader-5-pro-flasher verify si si_chip_V3605.ufw
flydigi-vader-5-pro-flasher flash --dry-run si si_chip_V3605.ufw
flydigi-vader-5-pro-flasher flash --loader br23loader.bin --backup si-before.bin si si_chip_V3605.ufw
```

SI requires administrator/root access to the exact storage interface. On Windows, both SI backup and physical SI flashing require an elevated process token **before** switching to BR23. If the token is not elevated, the command refuses without entering update mode. Start the trusted app/terminal via Run as administrator and approve UAC explicitly. Ordinary inspect and dry-run do not require elevation for this check.
On Linux, use a USB bus with only the controller and its upstream hubs.
The program temporarily suppresses automatic binding of the intermediate
Nintendo HID interface on that isolated bus, explicitly authorizes the
BR23 mass-storage interface, and restores the original authorization
default. If a valid SCSI node never appears, it stops without writing flash.
On Windows it waits for the storage driver on the original physical USB
port, verifies the BR23 USB parent and disk interface, then uses
[IOCTL_SCSI_PASS_THROUGH_DIRECT](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntddscsi/ni-ntddscsi-ioctl_scsi_pass_through_direct).
It never selects a disk by a guessed number or drive letter.

Before writing, the tool checks the target UFW and pinned loader hash,
verifies the RAM upload, reads all 512 KiB twice with distinct buffer
prefills, checks the exact 233472-byte source payload (including its factory
marker), and publishes a new, read-back-verified private backup. After
interactive confirmation, the complete source is compared again to that
backup before the first erase. Each erase and page write is independently
read back; the final exact comparison includes the complete target payload
and untouched 290816-byte tail. Only a verified read-only transient Windows
storage error may restart a read; writes are never retried automatically.
The original port, UID, Main/RF versions and new SI version are checked
on return. If entry fails on Linux, try a different USB port/controller;
USB 2.0 or a hub is not universally required. Do not disconnect in an
uncertain write state.

When a pre-write refusal can be proven, a guarded restart verifies the
original controller returned unchanged. `verify-si-written --backup-sha256
SHA USB_PORT TARGET_UFW PRIOR_BACKUP` checks an already-running public
loader after an interrupted postflight. It compares all bytes to the exact
target plus the saved prior tail without loading RAM, erasing, programming,
or restarting the controller.

### Read-only full SI backup before a transition

`backup-si LOADER OUTPUT` identifies one wired F5, enters its verified BR23
RAM-loader path, reads all 512 KiB twice using distinct buffer prefills,
atomically saves a new private backup file and verifies that the **unchanged**
controller returns at the same port after guarded RUN_APP. This is separate
from `flash`; no erase/program command is enabled. Use a private local
directory supporting exclusive hard-link publication (NTFS on Windows); an
existing output will never be overwritten. Linux still requires an isolated
USB bus and root, Windows administrator access to the exact storage device.

The legacy entry requires Main 7.1.5.4, RF 1.0.4.8 and reported SI 3.5.1.8 or
3.6.0.5. `backup-si --current-main LOADER OUTPUT` additionally allows the
specific GPA6 Main 7.2.2.8 / SI 3.6.0.5 / RF 1.0.4.8 entry frame independently
validated on the custom preview under Linux; the reported Main version alone
cannot prove that the installed binary is that custom build. Factory Main
entry and physical Windows backup remain unvalidated until tested. Use that
opt-in only for the known tested combination. An unknown/non-factory SI
payload can be backed up; the SHA-256 is reported without making that payload
eligible for native SI writes. All write restrictions remain unchanged.

If backup fails after mode entry, it does not blindly reset or retry. If the
double read and saved backup completed but the reset response disconnected,
only a verified unchanged normal return proves success. Keep power stable,
inspect the original port and loader before any separately initiated recovery.

For developers, `inspect-si-loader`, `probe-si-ram`, `dump-si-open`,
and `reset-si-open-loader` expose the corresponding
manual steps for an already-entered BR23 at the port reported by
`inspect`. The only persistent write command requires normal F5 identification and the integrated board-identity check; no raw manual write command is exposed.
The public protocol and UFW format references are
[jl-uboot-tool](https://github.com/kagaimiq/jl-uboot-tool),
[jl-misctools](https://github.com/kagaimiq/jl-misctools), and
[JieLi new firmware format](https://kagaimiq.github.io/jielie/datafmt/newfw.html).

### Firmware versions

| Factory set | Main | RF | Receiver |
| --- | --- | --- | --- |
| Legacy | 7.1.5.4 | 1.0.2.6 | 0.4.6.7 |
| Current | 7.2.2.8 | 1.0.4.8 | 0.4.8.5 |

Flydigi changed the USB protocol between the two sets. The updater speaks both.

To move from 7.1.x to 7.2.2.8, update in this order:

1. SI, the companion chip of the controller. `inspect` shows its version. This
   tool provides experimental native SI support for the exact factory transitions
   described above; for other versions use the official software. An SI older
   than 3.6.0.5 gives a warning for Main upgrades.
2. `rf`, to 1.0.4.8 or later. An older RF stops a Main update.
3. `main`.
4. `dongle`, with the cable unplugged.

To go back, write the factory Main 7.1.5.4. That does not roll back SI, RF, the
receiver or the settings.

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

Tested on Linux with one wired F5, SI 3.6.0.5 and RF 1.0.4.8: custom Main
7.2.2.8 to factory 7.1.5.4, to factory 7.2.2.8 and back to the custom build. Not
tested on hardware: a controller that never ran 7.2.x, other 7.1.x versions, and
the legacy RF and receiver.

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
bad or missing acknowledgement stops the transfer without a retry. Main 7.1.x is
an exception, see below.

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

Main 7.1.x answers the switch to update mode with an echo of the request, or
disconnects before it answers. The updater accepts that exact echo from 7.1.x
only. If the answer to a Main switch is missing, it goes on to wait for the
loader on the same port, which must still match all descriptors. A rejection
always stops the update.

Receiver 0.4.6.7 adds its version to the information reply without correcting
the checksum. The updater accepts that one difference from this receiver only.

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
