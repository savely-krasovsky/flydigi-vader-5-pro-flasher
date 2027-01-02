# flydigi-vader-5-pro-flasher

**English** | [Русский](README.ru.md)

[![CI](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/actions/workflows/ci.yml/badge.svg)](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/savely-krasovsky/flydigi-vader-5-pro-flasher)](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/releases/latest)

Unofficial firmware flasher for the Flydigi Vader 5 Pro and its USB receiver.
It writes factory and custom images from a file. No firmware of the controller is
included.

> [!WARNING]
> **A bad image or an interrupted update can brick the device, and there is no
> easy way back.** Every update here (Main, SI, radio and receiver) was tested
> on real devices, but mistakes are still possible. Use at your own risk.

## Quick start (Windows)

You need the controller, its receiver and a USB cable that carries data, not
only power.

**1. Download the flasher.** Take the `windows_amd64.zip` file from the
[latest release](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/releases/latest)
and unpack it into a new folder.

**2. Download the firmware** into the same folder:

| Part | Custom firmware | Factory firmware |
| --- | --- | --- |
| `rf`, controller radio | [F5-RF.bin](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/releases/latest/download/F5-RF.bin) | [1.0.4.8](https://api-web.cdn.flydigi.com/devicefirmwares/2026/12/02/OTA_F5_8208_V1048_1130.bin) |
| `main`, controller itself | [F5-Main.bin](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/releases/latest/download/F5-Main.bin) | [7.2.2.8](https://api-web.cdn.flydigi.com/devicefirmwares/2026/12/02/OTA_F5_MH2113_Refactor_V7228_1130.bin) |
| `si`, companion chip of the controller | [F5-SI.bin](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/releases/latest/download/F5-SI.bin) | 3.6.0.5, from [Space Station](docs/si.md#you-need) |
| `dongle`, USB receiver | [F5-Dongle.bin](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/releases/latest/download/F5-Dongle.bin) | [0.4.8.5](https://api-web.cdn.flydigi.com/devicefirmwares/2026/12/02/OTA_F5_Dongle_V0485_1130.bin) |

The custom one comes from
[flydigi-vader-5-pro-fw](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw),
which lists what it changes. Save the factory files too: you need them to go back.

**3. Close** Steam, games, Flydigi Space Station and browser tabs that use the
controller. Unplug the receiver and connect the controller with the cable.

**4. Open a terminal in the folder.** Click the address bar of the folder
window, type `powershell` and press Enter. Then run:

```powershell
.\flydigi-vader-5-pro-flasher.exe inspect
```

You should see the versions of your controller. If Main starts with `7.1`, stop
and update the controller with Flydigi's own software first.

**5. Flash the controller**, the radio first. Wait until each command has
finished:

```powershell
.\flydigi-vader-5-pro-flasher.exe flash F5-RF.bin
.\flydigi-vader-5-pro-flasher.exe flash F5-Main.bin
```

Each command asks you to type a phrase such as `FLASH main 1a2b3c4d`. Nothing is
written before that. **Do not touch the cable until the command has finished.** Its
last line starts with `Done:` when the image is installed, with `Nothing written:`
when there was nothing to do, and with `Error:` otherwise.

**6. Flash the SI chip.** It needs a terminal opened as administrator and more
care than the other chips: read [The SI chip](#the-si-chip) below first. Then run:

```powershell
.\flydigi-vader-5-pro-flasher.exe flash F5-SI.bin
```

**7. Flash the receiver.** Unplug the cable, plug in the receiver, turn on the
controller and wait until it connects. Then run:

```powershell
.\flydigi-vader-5-pro-flasher.exe flash F5-Dongle.bin
```

Done. The custom firmware reports the factory version numbers, so the versions
may look the same as before.

To go back, do the same with the factory files.

### If something goes wrong

| Message | What to do |
| --- | --- |
| Windows protected your PC | The program is not signed. Choose More info, then Run anyway |
| `no Vader 5 Pro found` | Try another cable and another USB port |
| `multiple F5 USB devices` | Leave only the cable or only the receiver connected |
| `close ... before flashing` | Quit that program, also from the tray |
| `the phrase did not match` | Nothing was written, try again |
| `expected wired F5 mode 0, got mode 1` | Move the mode switch on the back to another position and back, then try again |
| `the controller keeps its old Main image` | Keep the cable connected, wait two minutes and run `inspect` |
| `the state of the device is unknown` | Keep the cable connected and run `inspect`. If it does not show the device, save the message and [open an issue](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/issues) |

## Linux and macOS

The steps are the same, with `./flydigi-vader-5-pro-flasher` as the command.

On Linux run it with `sudo`, or save this as
`/etc/udev/rules.d/70-vader5-flasher.rules`:

```text
KERNEL=="hidraw*", ATTRS{idVendor}=="37d7", ATTRS{idProduct}=="2401", TAG+="uaccess"
SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ATTR{idVendor}=="37d7", ATTR{idProduct}=="2401", TAG+="uaccess"
SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ATTR{idVendor}=="0483", ATTR{idProduct}=="5720", TAG+="uaccess"
```

Then run `sudo udevadm control --reload-rules` and reconnect the device.

macOS is untested and cannot update `main` or `si`. If it blocks the program, run
`xattr -d com.apple.quarantine flydigi-vader-5-pro-flasher`. If it denies access to
the device, allow the terminal in Privacy & Security > Input Monitoring.

With Go 1.27.3 or later you can also build it yourself:

```sh
go install github.com/savely-krasovsky/flydigi-vader-5-pro-flasher@latest
```

## Commands

| Command | What it does |
| --- | --- |
| `inspect` | Shows the connected device and its versions |
| `verify IMAGE` | Checks an image without a device |
| `flash --dry-run IMAGE` | Checks the image and the device, writes nothing |
| `flash IMAGE` | Writes the image |
| `backup main [FILE]` | Saves the boot code of Main, which no image file holds |
| `backup si [FILE]` | Saves the whole flash of the SI chip |

The image tells which chip it is for, so no command names it. To have that checked,
put `main`, `rf`, `dongle` or `si` in front of the file: `flash main F5-Main.bin`
refuses an image for another chip. `--help` lists the options and the `main` and `si` commands
for developers. `verify` cannot tell whether an image will boot, so use only images
that you trust.

## The SI chip

SI is the companion chip of the controller: it runs Bluetooth and the Switch
mode and sits on the display board. The custom firmware has
an image for it too, `F5-SI.bin`. It goes over factory SI 3.6.0.5, which `inspect`
shows; an older SI is updated with the factory `si_chip_V3605.ufw` first.

Connect the controller with the cable, without the receiver, open the terminal
**as administrator** and run:

```powershell
.\flydigi-vader-5-pro-flasher.exe flash F5-SI.bin
```

The command saves the flash of the chip to `si-backup-DATE-TIME.bin` before it
writes. The same command with `si_chip_V3605.ufw` goes back to the factory
firmware.

Read [SI updates](docs/si.md) before you try: an SI image that does not start
cannot be replaced over USB.

## Updating from 7.1.x

| Factory set | Main | RF | Receiver |
| --- | --- | --- | --- |
| Legacy | 7.1.5.4 | 1.0.2.6 | 0.4.6.7 |
| Current | 7.2.2.8 | 1.0.4.8 | 0.4.8.5 |

Flydigi's own software is the easy way. With this tool, keep to this order:

1. `rf`, to 1.0.4.8. Main 7.2.x is refused before that.
2. `si`, to 3.6.0.5. It is a companion chip of the controller, and its update is
   experimental: see [SI updates](docs/si.md).
3. `main`.
4. `dongle`.

Only a controller that had already run 7.2.x was taken from 7.1.5.4 to 7.2.2.8
with this tool. Writing Main 7.1.5.4 goes back, but leaves the other chips as they
are.

## More

- [How an update works](docs/how-it-works.md): checks, the Main loader, the Main backup.
- [SI updates](docs/si.md): what can be written, backup, and what to do when it stops.

## Development

```sh
golangci-lint run
go test ./...
go build -trimpath .
```

Tests use simulated devices and the factory images in
[`internal/testkit/testdata`](internal/testkit/testdata/).
Pushing a `v*` tag publishes a release with [GoReleaser](https://goreleaser.com).

## Credits

- [vader5-linux-updater](https://github.com/Deneby67/vader5-linux-updater), the
  Linux updater that inspired this tool and served as a protocol reference.
- [AltMugen](https://github.com/AltMugen), who added the SI updates and the
  support for Main 7.1.x.
- [jl-uboot-tool](https://github.com/kagaimiq/jl-uboot-tool) and
  [jl-misctools](https://github.com/kagaimiq/jl-misctools), the references for the
  SI protocol and file format. The flasher contains `br23loader.bin` of the first,
  the loader it starts in the RAM of the SI chip.
- [telesma-app/hid](https://github.com/telesma-app/hid) for the access to the device.

[MIT license](LICENSE). Not affiliated with Flydigi.
