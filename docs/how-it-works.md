# How an update works

**English** | [Русский](how-it-works.ru.md)

Every chip is updated in the same order: the image is checked, the device is
identified, you confirm, the chip is written and verified, and the updater waits
for the device and reports what it runs. The image itself tells which chip it is
for. Ctrl+C stops a command at its next step, and the last line says in which
state the device is.

`inspect` and `--dry-run` read the board identity, the versions and the CRC of the
installed radio image. They never enter update mode.

`flash` repeats these checks after the confirmation. A radio or receiver image
whose CRC is already installed is skipped. Main reports no CRC, so it is always
written.

## Image checks

- Radio and receiver: boot header, length, CRC, USB descriptors, and that the
  image leaves the persistent settings alone.
- Main has no length or CRC of its own. The vector table, the size, a settings key
  of the F5 and the USB loader needed for later updates are checked. Factory Main
  7.1.5.4 lacks that key and is accepted by its SHA-256.

## Radio and receiver

The receiver takes the image directly. The radio is first switched to update mode,
and a bad or missing answer stops the update.

Afterwards the updater waits up to a minute for the same port, board, Main
version and the CRC of the new image. It does not read back the flash.

## Main

Main contains its own USB loader (`0483:5720`, "MH Offline Downloader"), which
appears on the same port. It writes to a spare slot, so the running firmware stays
in place. The updater reads the slot back, and only then stores the record that
tells the boot code to install it.

The loader leaves update mode by itself after 120 seconds. Until the record is
stored, a failed update changes nothing.

After the restart the updater checks the port, the board and the radio image and
prints the new Main version. It cannot tell a custom build from the factory one
with the same version number.

On Linux the old USB connection can get stuck during the switch. The updater then
resets that port once.

## Differences of Main 7.1.x

- It answers the switch to update mode with an echo of the request, or disconnects
  without an answer. Only 7.1.x may do that. The loader must still appear on the
  same port and match all descriptors, and a rejection always stops the update.
- Receiver 0.4.6.7 adds its version to the information reply without correcting the
  checksum. That one difference is accepted.

## Main backup

```sh
flydigi-vader-5-pro-flasher backup main
```

This saves the boot code and both activation records (`0x08000000`-`0x08004fff`)
to `main-boot-DATE-TIME.bin`; `backup main FILE` names the file. No update file
contains them, and you would need them to repair the controller with a debug probe.
Nothing is written or erased, and an existing file is not overwritten. The
controller restarts afterwards.

Developers can read any other range inside the 1 MiB of flash:

```sh
flydigi-vader-5-pro-flasher main dump --start 0x080e0000 --size 0x20000 settings.bin
```

What takes longer than two minutes has to be read in parts. Reading the Main
flash was tested on Windows only.
