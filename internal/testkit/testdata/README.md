# Factory files for the tests

These files are unmodified vendor binaries, kept so that the tests run against
the real images. They are not covered by the license of this repository and
are not part of release builds.

| File | Version | Source |
| --- | --- | --- |
| `main_chip_V7228.bin` | Main 7.2.2.8 | [Flydigi CDN](https://api-web.cdn.flydigi.com/devicefirmwares/2026/12/02/OTA_F5_MH2113_Refactor_V7228_1130.bin) |
| `rf_chip_V1048.bin` | RF 1.0.4.8 | [Flydigi CDN](https://api-web.cdn.flydigi.com/devicefirmwares/2026/12/02/OTA_F5_8208_V1048_1130.bin) |
| `dongle_chip_V0485.bin` | Dongle 0.4.8.5 | [Flydigi CDN](https://api-web.cdn.flydigi.com/devicefirmwares/2026/12/02/OTA_F5_Dongle_V0485_1130.bin) |
| `main_chip_V7154.bin` | Main 7.1.5.4 | Space Station 5.1.0.12, `app/firmware/bin/controller/f5/4.0/` |
| `si_chip_V3518.ufw` | SI 3.5.1.8 | Space Station 5.1.0.12, `app/firmware/bin/controller/f5/4.0/` |
| `si_chip_V3605.ufw` | SI 3.6.0.5 | Space Station 5.1.0.12, `app/firmware/bin/controller/f5/5.0/` |
| `br23loader.bin` | BR23 USB loader | [jl-uboot-tool](https://github.com/kagaimiq/jl-uboot-tool/tree/main/data/loaderblobs/usb) |

`SHA256SUMS` lists their digests. The tests also check each file against the
digest or checksum pinned in the code.
