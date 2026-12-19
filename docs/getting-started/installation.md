# Installation

[Documentation index](../index.md) · [USB/IP prerequisites](usbip.md)

## DS4Windows on Windows x64

Use [Pav-Osmolski/DS4Windows Releases](https://github.com/Pav-Osmolski/DS4Windows/releases)
and follow [the app setup guide](https://pav-osmolski.github.io/DS4Windows/docs/getting-started/).
The Setup EXE includes the matching **VIIPER (DS4Windows fork)** build and USB/IP
driver. Portable users extract the entire package to keep its backend files. Use **Settings > Components > Install / Repair
VIIPER** when requested. Restart Windows if setup asks.

Installed copies use `%ProgramFiles%\DS4Windows\VIIPER`; portable copies keep
their backend beside DS4Windows. The app verifies the expected executable,
USB/IP files, ABI and API readiness. Avoid a separate standalone service that
competes with this ownership.

DS4Windows has pinned usbip-win2 **0.9.8.1 x64** since **5.0.15** with VIIPER
**0.1.10**. Use the driver and backend shipped with the DS4Windows release you
installed. Check the build under **Settings > Components**. See [USB/IP](usbip.md) for the prerequisites and [startup diagnostics](../startup-diagnostics.md)
for failed checks.
The app's unsigned release status is documented on its release page; driver
signing and app signing are separate properties.

## Standalone development

The VIIPER server is a userspace executable, but Windows virtual attachment
still needs the matching kernel driver. Check
[this fork's releases](https://github.com/Pav-Osmolski/VIIPER/releases) for actual
available assets, or [build from source](#building-from-source).
Do not assume every operating system/architecture has a published binary.

The legacy Windows install script is gated for deliberate standalone developer
use. Inspect `scripts/install.ps1` in your checkout before using it; it requires
`VIIPER_DEVELOPER_STANDALONE=1` and `-DeveloperStandalone`. It is not a supported
DS4Windows installation path. Ordinary users should use the app's setup/repair
controls. This checkout has no maintained `scripts/install.sh`; the former
download-and-execute instructions for that file are obsolete.

For Linux development, use the distribution's USB/IP client and `vhci-hcd`.
See [USB/IP](usbip.md); package names, permissions and kernel availability depend
on the distribution. Run the server using [CLI configuration](../cli/configuration.md).

## Building from source

Use the Go toolchain specified in `go.mod` (currently **1.27.2**) and install
`just` to run the build recipe:

```powershell
git clone https://github.com/Pav-Osmolski/VIIPER.git
cd VIIPER
just build Release
```

By default, the executable is `dist/viiper.exe` on Windows or `dist/viiper` on
Linux; cross-build recipes can choose other output names. See
[Development](../development.md) for testing and generated clients.

## libVIIPER

libVIIPER embeds emulation in a shared library rather than a separate server.
Build it with `just build-libVIIPER Release`; this requires CGO and a compatible
C toolchain. Output is under `dist/libVIIPER/`. Do not assume the fork release
contains prebuilt shared libraries; inspect its actual assets.

The core/library licensing differs from generated TCP clients. See
[libVIIPER](../libviiper/overview.md) and the repository licenses before embedding.
