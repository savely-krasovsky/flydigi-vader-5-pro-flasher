# flydigi-vader-5-pro-flasher

[English](README.md) | **Русский**

[![CI](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/actions/workflows/ci.yml/badge.svg)](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/savely-krasovsky/flydigi-vader-5-pro-flasher)](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/releases/latest)

Неофициальный прошивальщик для геймпада Flydigi Vader 5 Pro и его USB-приёмника.
Записывает заводские и кастомные прошивки из файла. Самих прошивок геймпада в
комплекте нет.

> [!WARNING]
> **Плохой образ или прерванное обновление могут превратить устройство в кирпич,
> и простого способа его оживить нет.** Все обновления (Main, SI, радио и
> приёмник) проверены на настоящих устройствах, но ошибки всё равно возможны. Всё
> делаете на свой страх и риск.

## Быстрый старт (Windows)

Понадобятся геймпад, его приёмник и USB-кабель, который передаёт данные, а не
только заряжает.

**1. Скачайте прошивальщик.** Возьмите файл `windows_amd64.zip` из
[последнего релиза](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/releases/latest)
и распакуйте его в новую папку.

**2. Скачайте прошивки** в ту же папку:

| Часть | Кастомная прошивка | Заводская прошивка |
| --- | --- | --- |
| `rf`, радио геймпада | [F5-RF.bin](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/releases/latest/download/F5-RF.bin) | [1.0.4.8](https://api-web.cdn.flydigi.com/devicefirmwares/2026/12/02/OTA_F5_8208_V1048_1130.bin) |
| `main`, сам геймпад | [F5-Main.bin](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/releases/latest/download/F5-Main.bin) | [7.2.2.8](https://api-web.cdn.flydigi.com/devicefirmwares/2026/12/02/OTA_F5_MH2113_Refactor_V7228_1130.bin) |
| `si`, вспомогательный чип геймпада | [F5-SI.bin](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/releases/latest/download/F5-SI.bin) | 3.6.0.5, из [Space Station](docs/si.ru.md#что-понадобится) |
| `dongle`, USB-приёмник | [F5-Dongle.bin](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw/releases/latest/download/F5-Dongle.bin) | [0.4.8.5](https://api-web.cdn.flydigi.com/devicefirmwares/2026/12/02/OTA_F5_Dongle_V0485_1130.bin) |

Кастомная прошивка берётся из
[flydigi-vader-5-pro-fw](https://github.com/savely-krasovsky/flydigi-vader-5-pro-fw),
там же описано, что в ней изменено. Заводские файлы тоже сохраните: без них не
вернуться назад.

**3. Закройте** Steam, игры, Flydigi Space Station и вкладки браузера, которые
работают с геймпадом. Отключите приёмник и подключите геймпад кабелем.

**4. Откройте терминал в этой папке.** Щёлкните по адресной строке окна папки,
введите `powershell` и нажмите Enter. Затем выполните:

```powershell
.\flydigi-vader-5-pro-flasher.exe inspect
```

Должны появиться версии вашего геймпада. Если версия Main начинается с `7.1`,
остановитесь и сначала обновите геймпад официальной программой Flydigi.

**5. Прошейте геймпад**, начиная с радио. Дождитесь завершения каждой команды:

```powershell
.\flydigi-vader-5-pro-flasher.exe flash F5-RF.bin
.\flydigi-vader-5-pro-flasher.exe flash F5-Main.bin
```

Каждая команда попросит ввести фразу вида `FLASH main 1a2b3c4d`. До этого ничего не
записывается. **Не трогайте кабель, пока команда не завершится.** Последняя строка начинается с
`Done:`, если образ установлен, с `Nothing written:`, если делать было нечего, и с
`Error:` во всех остальных случаях.

**6. Прошейте чип SI.** Для него нужен терминал, открытый от имени администратора,
и больше внимания, чем для остальных чипов: сначала прочитайте [Чип SI](#чип-si)
ниже. Затем выполните:

```powershell
.\flydigi-vader-5-pro-flasher.exe flash F5-SI.bin
```

**7. Прошейте приёмник.** Отключите кабель, вставьте приёмник, включите геймпад и
подождите, пока он подключится. Затем выполните:

```powershell
.\flydigi-vader-5-pro-flasher.exe flash F5-Dongle.bin
```

Готово. Кастомная прошивка показывает заводские номера версий, поэтому версии могут
выглядеть так же, как раньше.

Чтобы вернуться назад, проделайте то же самое с заводскими файлами.

### Если что-то пошло не так

| Сообщение | Что делать |
| --- | --- |
| Система Windows защитила ваш компьютер | Программа не подписана. Нажмите «Подробнее», затем «Выполнить в любом случае» |
| `no Vader 5 Pro found` | Устройство не найдено. Попробуйте другой кабель и другой USB-порт |
| `multiple F5 USB devices` | Оставьте подключённым что-то одно: кабель или приёмник |
| `close ... before flashing` | Закройте указанную программу, в том числе в трее |
| `the phrase did not match` | Фраза не совпала. Ничего не записано, попробуйте ещё раз |
| `expected wired F5 mode 0, got mode 1` | Передвиньте переключатель режима на задней стороне в другое положение и обратно, затем попробуйте ещё раз |
| `the controller keeps its old Main image` | Старая прошивка на месте. Не отключайте кабель, подождите две минуты и выполните `inspect` |
| `the state of the device is unknown` | Не отключайте кабель и выполните `inspect`. Если устройство не показывается, сохраните сообщение и [создайте issue](https://github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/issues) |

## Linux и macOS

Шаги те же, команда – `./flydigi-vader-5-pro-flasher`.

В Linux запускайте её через `sudo` или сохраните эти правила в
`/etc/udev/rules.d/70-vader5-flasher.rules`:

```text
KERNEL=="hidraw*", ATTRS{idVendor}=="37d7", ATTRS{idProduct}=="2401", TAG+="uaccess"
SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ATTR{idVendor}=="37d7", ATTR{idProduct}=="2401", TAG+="uaccess"
SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ATTR{idVendor}=="0483", ATTR{idProduct}=="5720", TAG+="uaccess"
```

Затем выполните `sudo udevadm control --reload-rules` и переподключите устройство.

На macOS программа не проверялась, обновить `main` и `si` там нельзя. Если система
блокирует программу, выполните
`xattr -d com.apple.quarantine flydigi-vader-5-pro-flasher`. Если нет доступа к
устройству, разрешите его терминалу в разделе «Конфиденциальность и безопасность» >
«Мониторинг ввода».

С Go 1.27.3 или новее программу можно собрать самостоятельно:

```sh
go install github.com/savely-krasovsky/flydigi-vader-5-pro-flasher@latest
```

## Команды

| Команда | Что делает |
| --- | --- |
| `inspect` | Показывает подключённое устройство и его версии |
| `verify IMAGE` | Проверяет образ без устройства |
| `flash --dry-run IMAGE` | Проверяет образ и устройство, ничего не записывает |
| `flash IMAGE` | Записывает образ |
| `backup main [FILE]` | Сохраняет загрузочный код Main, которого нет ни в одном образе |
| `backup si [FILE]` | Сохраняет всю флеш-память чипа SI |

`IMAGE` – файл прошивки. По нему видно, для какого он чипа, поэтому чип в командах
не называют. Чтобы программа это сверила, напишите перед файлом `main`, `rf`,
`dongle` или `si`: `flash main F5-Main.bin` откажется от образа для другого чипа.
Параметры и команды `main` и `si` для разработчиков показывает `--help`. `verify` не может
определить, запустится ли образ, поэтому используйте только те образы, которым
доверяете.

## Чип SI

SI – вспомогательный чип геймпада: на нём работают Bluetooth и режим Switch, и он
стоит на плате с дисплеем. В кастомной прошивке для
него тоже есть образ, `F5-SI.bin`. Он записывается поверх заводского SI 3.6.0.5, версию
показывает `inspect`; более старый SI сначала обновите заводским `si_chip_V3605.ufw`.

Подключите геймпад кабелем, без приёмника, откройте терминал **от имени
администратора** и выполните:

```powershell
.\flydigi-vader-5-pro-flasher.exe flash F5-SI.bin
```

Перед записью команда сохраняет флеш-память чипа в `si-backup-ДАТА-ВРЕМЯ.bin`. Та же
команда с `si_chip_V3605.ufw` возвращает заводскую прошивку.

Сначала прочитайте [Обновление SI](docs/si.ru.md): образ SI, который не запускается,
по USB заменить нельзя.

## Обновление с 7.1.x

| Заводской набор | Main | RF | Приёмник |
| --- | --- | --- | --- |
| Старый | 7.1.5.4 | 1.0.2.6 | 0.4.6.7 |
| Текущий | 7.2.2.8 | 1.0.4.8 | 0.4.8.5 |

Проще всего обновиться официальной программой Flydigi. Если обновляете этим
прошивальщиком, соблюдайте порядок:

1. `rf` до 1.0.4.8. Без этого Main 7.2.x не запишется.
2. `si` до 3.6.0.5. Это вспомогательный чип геймпада, его обновление
   экспериментальное: см. [Обновление SI](docs/si.ru.md).
3. `main`.
4. `dongle`.

Этим прошивальщиком с 7.1.5.4 на 7.2.2.8 обновляли только геймпад, на котором 7.2.x
уже когда-то стояла. Запись Main 7.1.5.4 возвращает старую версию, но остальные чипы
не трогает.

## Подробнее

- [Как проходит обновление](docs/how-it-works.ru.md): проверки, загрузчик Main,
  резервная копия Main.
- [Обновление SI](docs/si.ru.md): что можно записать, резервная копия и что делать,
  если запись остановилась.

## Разработка

```sh
golangci-lint run
go test ./...
go build -trimpath .
```

Тесты работают с имитацией устройств и заводскими образами из
[`internal/testkit/testdata`](internal/testkit/testdata/). Отправка тега `v*` публикует релиз через
[GoReleaser](https://goreleaser.com).

## Благодарности

- [vader5-linux-updater](https://github.com/Deneby67/vader5-linux-updater) –
  программа обновления для Linux, которая вдохновила на этот проект и послужила
  справочником по протоколу.
- [AltMugen](https://github.com/AltMugen) – обновление SI и поддержка Main 7.1.x.
- [jl-uboot-tool](https://github.com/kagaimiq/jl-uboot-tool) и
  [jl-misctools](https://github.com/kagaimiq/jl-misctools) – справочники по протоколу
  и формату файлов SI. В прошивальщик встроен `br23loader.bin` из первого: этот
  загрузчик запускается в оперативной памяти чипа SI.
- [telesma-app/hid](https://github.com/telesma-app/hid) – доступ к устройству.

[Лицензия MIT](LICENSE). Проект не связан с Flydigi.
