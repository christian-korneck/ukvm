# ukvm

A silly, vibe-coded KVM experiment: USB keyboard/mouse from a Linux system to another host via UDC (`/sys/class/udc`) or USB-IP over Thunderbolt networking. See AI generated docs below.
It works, but it's really just an experiment in early stage. Unsupported & use at your own risk.

-------------------------------

# ukvm - docs

`ukvm` turns a Linux machine with a USB device controller (UDC) into a
plain USB keyboard and mouse for the computer at the other end of the
cable. While it runs, the local keyboards and pointing devices are grabbed
exclusively, and their input goes to the remote computer as standard USB
HID reports. The remote side needs no software. Any OS, or a BIOS/UEFI
setup screen, sees a regular keyboard and mouse.

## Usage

```
sudo ukvm                 # use the first UDC, absolute mouse
sudo ukvm -d fe980000.usb # pick a UDC
ukvm --list               # list UDCs (no root needed)
sudo ukvm -m relative     # relative mouse, e.g. for BIOS setup screens
sudo ukvm -e k            # escape sequence Enter ~ k instead of Enter ~ ,
```

| Option | Meaning |
|---|---|
| `-l`, `--list` | List USB device controllers and their state. |
| `-d`, `--device UDC` | UDC to use. The default is the first one; ukvm fails if there is none. |
| `-e`, `--escape-key CHAR` | Last key of the escape sequence (default `,`). |
| `-m`, `--mouse absolute\|relative` | Pointer mode (default `absolute`, see below). |
| `--desktop WxH` | Local desktop size for absolute mode (default: detected). |
| `--layout L[:V]` | Local XKB layout used to recognize the escape sequence, e.g. `de` or `us:intl` (default: detected). |
| `--input PATHS` | Grab only these `/dev/input/event*` devices (comma separated). By default all keyboards and pointing devices are grabbed. |
| `-n`, `--network-tb` | Export over USB/IP on a Thunderbolt network link instead of a USB device controller (see below). |
| `-v`, `--verbose` | Verbose output. |

### Leaving ukvm

Type **Enter `~` `,`**, like ssh's `Enter ~ .`. The sequence is also
recognized right after start. `~~` sends a single `~`. A `~` followed by
any other key sends both keys. The `~` and `,` of a completed sequence are
not sent to the remote. On exit, ukvm releases all keys on the remote,
ungrabs the local devices and unplugs the USB gadget.

The sequence is recognized by the character a key produces on the *local*
keyboard layout (via xkbcommon), so it works with any layout, including
dead-key layouts such as `us(intl)`. The layout is taken from `--layout`,
the `XKB_DEFAULT_*` variables, `/etc/vconsole.conf`, `/etc/default/keyboard`
or `/etc/X11/xorg.conf.d/00-keyboard.conf`, in that order.

### Mouse modes

The remote always sees three pointing-related devices next to the keyboard:
a boot-protocol relative mouse, an absolute pointer and a media-key
(consumer control) device.

- **absolute** (default): the local desktop is mapped onto the whole remote
  screen. Moving the pointer across your local desktop moves it across the
  whole remote screen, at the same speed and acceleration as on your
  desktop. The local desktop size is read from the Wayland compositor (its
  logical size, so HiDPI scaling and multiple monitors are handled), or
  from the connected DRM outputs. Clicks and scrolling before the first
  movement go through the relative mouse, so they act where the remote
  pointer currently is.
- **relative**: relative motion on the boot mouse. Use this where absolute
  pointers are not supported, which is most BIOS/UEFI setup screens. Mice
  send their raw motion, so the remote applies its own acceleration as it
  would for any mouse.

### Thunderbolt network mode (`-n`, `--network-tb`)

If the USB device controller can't be used (see the known issues below),
ukvm can export the same keyboard and mouse over **USB/IP** on a
Thunderbolt network link instead:

```
sudo ukvm -n
```

What ukvm does automatically:
- loads `usbip-vudc` (the kernel's software UDC) and binds the gadget to it
- waits for the Thunderbolt network interface (thunderbolt-net) to come up
- uses its IPv4 address, or assigns a link-local one if the system doesn't
- serves USB/IP on port 3240, on that address only, and prints the command
  for the remote side

The remote computer needs a USB/IP client. On **Windows**, install
[usbip-win2](https://github.com/vadimgrn/usbip-win2), then run the command
ukvm prints, e.g.:

```
usbip attach -r ukvm -b usbip-vudc.0
usbip port --stash        # re-attach automatically from now on, also after reboots
```

ukvm answers to the name `ukvm` (LLMNR) and `ukvm.local` (mDNS) on the
Thunderbolt link. If the name doesn't resolve, use the address ukvm prints.

Windows then sees a normal USB keyboard and mouse. macOS has no USB/IP
client, and a BIOS can't use this mode. It needs a Thunderbolt cable
between two Thunderbolt-capable computers.

#### Faster automatic re-attach on Windows

By default usbip-win2 retries after 30 s, then waits 1.5× longer each time,
up to 8 minutes, and gives up after 20 attempts (about 2 hours). To retry
every second for as long as possible, run in an administrator terminal:

```
reg add HKLM\SYSTEM\CurrentControlSet\Services\usbip2_ude\Parameters /v ReattachFirstDelay /t REG_DWORD /d 1 /f
reg add HKLM\SYSTEM\CurrentControlSet\Services\usbip2_ude\Parameters /v ReattachMaxDelay /t REG_DWORD /d 1 /f
reg add HKLM\SYSTEM\CurrentControlSet\Services\usbip2_ude\Parameters /v ReattachMaxAttempts /t REG_DWORD /d 4294967295 /f
```

The driver reads these values when its device starts. To apply them,
disable and re-enable "USBip 3.X Emulated Host Controller" in Device
Manager (under "Universal Serial Bus controllers"), or reboot. The settings
persist.

The driver caps the total retry time at 72 hours; this is hardcoded
(`MAX_TOTAL_DELAY` in usbip-win2's `drivers/ude/vhci.cpp`). After that, start
the attempts again with `usbip attach --stashed`, by re-enabling the device,
or by rebooting. Don't set `ReattachMaxAttempts` to 0, which turns automatic
re-attach off.

## Requirements

- Linux with USB gadget support: a UDC in `/sys/class/udc`, and
  `CONFIG_USB_CONFIGFS` and `CONFIG_USB_CONFIGFS_F_HID`. ukvm mounts
  configfs and loads `libcomposite` if needed.
- Root, for configfs and exclusive access to `/dev/input`.
- `libinput`, `libudev` and (optionally) `libxkbcommon` shared libraries.
  They are loaded at runtime, so building needs no C toolchain or headers.
  Without libxkbcommon, the escape sequence assumes a US layout.

## Building

```
CGO_ENABLED=0 go build -o ukvm .
go test ./...
```

## How it works

- `internal/gadget` creates a composite gadget in configfs (Linux
  Foundation VID/PID 0x1d6b:0x0104) with four HID functions. Like real
  keyboards and mice they have interrupt IN endpoints only; keyboard LEDs
  arrive as SET_REPORT. The gadget is bound to the UDC and removed on exit.
  A gadget left over from a crashed run is cleaned up on the next start.
- `internal/input` uses libinput (through purego) on seat0, so acceleration,
  tapping, scrolling and palm detection behave as on the desktop for any
  mouse, touchpad or trackpoint. Devices are grabbed with `EVIOCGRAB` only
  when no key or button is held on them, so the desktop never misses a key
  release, such as the Enter that started ukvm. Power buttons, lid switches,
  touch screens and tablets are not grabbed.
- `internal/escape` is the escape-sequence state machine.
- `internal/hid` holds the report descriptors and encoders, the evdev to
  HID usage tables, and a non-blocking writer per `/dev/hidgN`. A host that
  stops polling never blocks input handling; ukvm warns when the host does
  not read reports.

## Limitations and known issues

- The local cursor stays where it is while ukvm runs. The local screen may
  idle-lock, because the desktop sees no input.
- Absolute mode does not work in most BIOS menus; use `-m relative` there.
- No USB remote wakeup.
- macOS may ask to allow the new accessory ("Allow accessories to connect")
  and may show the Keyboard Setup Assistant for an unknown keyboard.
- **Apple Silicon (Asahi Linux, `dwc3-apple`)**, as observed while
  developing ukvm on a MacBook Pro connected to another Mac:
  - The host only detects the gadget on a fresh cable plug. Plug the cable
    in while ukvm is waiting.
  - Between two dual-role USB-C machines, which side becomes USB host is
    decided at plug time. A UDC only exists while this machine is the USB
    device. With external power (for example from a dock), this machine
    tends to become the host.
  - The controller stops working right after `SET_CONFIGURATION`, so the
    host never attaches its HID drivers. ukvm then reports "the host is not
    reading reports". The likely cause: device links come up USB 2.0 only,
    the USB3 PIPE runs on the PHY's dummy backend, and dwc3 doesn't set
    `GUCTL1.DEV_FORCE_20_CLK_FOR_30_CLK` because the controller runs at
    SuperSpeed. That can't be changed from user space. Use `-n` instead.
