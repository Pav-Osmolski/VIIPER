<img src="docs/viiper.svg" align="right" width="128" alt="VIIPER logo" />

# VIIPER (DS4Windows fork)

[![Build](https://github.com/Pav-Osmolski/VIIPER/actions/workflows/snapshots.yml/badge.svg)](https://github.com/Pav-Osmolski/VIIPER/actions)

**Virtual Input over IP EmulatoR** — a userspace virtual USB device framework
built on USB/IP, used as the controller backend for
[Pav-Osmolski/DS4Windows](https://github.com/Pav-Osmolski/DS4Windows).

This fork continues [hbashton/VIIPER](https://github.com/hbashton/VIIPER),
which builds on [Alia5/VIIPER](https://github.com/Alia5/VIIPER).

## Use with DS4Windows

Download the matching x64 package from
[DS4Windows Releases](https://github.com/Pav-Osmolski/DS4Windows/releases).
The Setup EXE includes VIIPER and the pinned USB/IP driver. Portable packages
include their matching backend; extract the complete archive. Use
**Settings > Components > Install / Repair VIIPER** if the app requests repair, and restart
Windows when setup asks. Use the backend shipped with your DS4Windows build.
**Settings > Components** shows the selected backend's build identity. For the
original project and its downloads, visit [Alia5/VIIPER](https://github.com/Alia5/VIIPER).

Windows 11 x64 is recommended for DS4Windows. Users have confirmed that it also
runs on Windows 10 Home and Pro 22H2. Consult the app release notes for signing
status. [Windows and .NET compatibility](https://pav-osmolski.github.io/DS4Windows/docs/development/#net-10-compatibility)

## Features

- Virtual Xbox 360, Xbox One/Series, DualShock 3, DualShock 4, DualSense/Edge,
  Switch 2 Pro and Nintendo GameCube Controller for Switch 2. [Device protocols](docs/devices/overview.md)
- Native controller feedback, adaptive triggers, audio and microphone transport
  where supported by the device, matching feeder and physical connection.
- Input-only **Generic Joystick** for DirectInput and WinMM, with six axes,
  sixteen buttons and a POV hat from VIIPER 0.1.19. [Device protocol and USB identity notice](docs/devices/genericjoystick.md#usb-identity-compatibility)
- Generic keyboard and mouse devices for feeder applications.
- TCP management and binary device streams, plus generated client libraries.

VIIPER presents USB devices; DS4Windows maps and forwards physical-controller
input and feedback. Virtual emulation does not guarantee every game or hardware feature.

## Develop

See [Documentation](docs/index.md) for installation, API, device protocols,
build instructions and historical validation. [CHANGELOG.md](CHANGELOG.md)
contains release history. Standalone deployment is a developer path and must
not compete with DS4Windows-managed startup and ownership.

Report backend bugs in [this fork's issues](https://github.com/Pav-Osmolski/VIIPER/issues).
Report app UI or mapping bugs in [DS4Windows issues](https://github.com/Pav-Osmolski/DS4Windows/issues).

The server/core are GPL-3.0-or-later; generated client libraries retain their
documented MIT licensing. See [LICENSE.txt](LICENSE.txt) and component notices.
Credits include Peter Repukat, Alia5 contributors, hbashton, USB/IP, usbip-win2,
and the controller/audio research community.
