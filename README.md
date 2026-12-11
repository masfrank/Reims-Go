<p align="center">
  <strong>English</strong> · <a href="./README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="https://reims.dev/en">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="./.github/readme/banner-dark.svg" />
      <img src="./.github/readme/banner-light.svg" width="440" alt="Reims-Go" />
    </picture>
  </a>
</p>

<p align="center">
  <strong>A macOS virtual machine for Windows. GPU-accelerated, ready out of the box.</strong>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/macOS-Tahoe%2026-3b8cff?style=flat-square&logo=apple&logoColor=white&labelColor=1f2433" alt="macOS Tahoe 26" />
  <img src="https://img.shields.io/badge/Windows-10%20%7C%2011%20x64-3b8cff?style=flat-square&labelColor=1f2433" alt="Windows 10 | 11 x64" />
  <a href="https://github.com/Nwflower/Reims-Go/releases/latest"><img src="https://img.shields.io/github/v/release/Nwflower/Reims-Go?style=flat-square&label=release&color=3b8cff&labelColor=1f2433" alt="Latest release" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-3b8cff?style=flat-square&labelColor=1f2433" alt="License Apache-2.0" /></a>
  <a href="https://discord.gg/Tj682rW5rS"><img src="https://img.shields.io/badge/Discord-Join-3b8cff?style=flat-square&logo=discord&logoColor=white&labelColor=1f2433" alt="Discord" /></a>
  <a href="https://qm.qq.com/q/TBmRJlVbSo"><img src="https://img.shields.io/badge/QQ%20Group-1136042744-3b8cff?style=flat-square&logo=qq&logoColor=white&labelColor=1f2433" alt="QQ Group 1136042744" /></a>
</p>

<p align="center">
  <a href="https://trendshift.io/repositories/385884?utm_source=trendshift-badge&amp;utm_medium=badge&amp;utm_campaign=badge-trendshift-385884" target="_blank" rel="noopener noreferrer"><img src="https://trendshift.io/api/badge/trendshift/repositories/385884/daily?language=Go" alt="Nwflower%2FReims-Go | Trendshift" width="250" height="55"/></a>
</p>

<p align="center">
  <a href="https://github.com/Nwflower/Reims-Go/releases/latest"><strong>Download</strong></a> ·
  <a href="https://reims.dev/en">Website</a> ·
  <a href="https://reims.dev/en/docs/quick-start">Docs</a> ·
  <a href="#quick-start">Quick Start</a> ·
  <a href="#faq">FAQ</a> ·
  <a href="./CHANGELOG.md">Changelog</a> ·
  <a href="#community">Community</a>
</p>

<br />

<p align="center">
  <img src="./.github/readme/hero.webp" width="100%" alt="Reims-Go main window showing the VM page in light mode and the Engine page in dark mode" />
</p>

<br />

Reims-Go is a community-built Windows desktop app for [reims-vgpu](https://github.com/steelbrain/reims-vgpu). Installing the runtime, downloading macOS, creating VMs and using them day to day all happen in one window.

> [!NOTE]
> Early development. Testing so far has focused on NVIDIA RTX GPUs and macOS Tahoe 26; please report other setups to the [community](#community).

<p align="center">
  <a href="https://github.com/Nwflower/Reims-Go/releases/latest"><img src="https://img.shields.io/badge/Download-Windows%20x64-3b8cff?style=for-the-badge&logo=github&logoColor=white&labelColor=1f2433" alt="Download from GitHub Releases" /></a>
</p>

## Features

### GPU acceleration

macOS Metal graphics run on your Windows discrete GPU through Vulkan.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./.github/readme/feature-gpu-en-dark.svg" />
    <img src="./.github/readme/feature-gpu-en-light.svg" width="100%" alt="GPU acceleration diagram: Metal apps, guest driver, virtual GPU, metal2vulkan, host GPU" />
  </picture>
</p>

### No typing during install

Installers come straight from Apple, and one click in Recovery starts the install.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./.github/readme/feature-install-en-dark.svg" />
    <img src="./.github/readme/feature-install-en-light.svg" width="100%" alt="Install flow diagram: download and setup are automatic, then three clicks" />
  </picture>
</p>

### Works with Windows

Clipboard, shared folders, drag-and-drop file transfer and Windows IMEs just work, plus SSH and VS Code Remote-SSH.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./.github/readme/feature-interop-en-dark.svg" />
    <img src="./.github/readme/feature-interop-en-light.svg" width="100%" alt="Interop diagram: clipboard, shared folder, drag-and-drop, IME and SSH" />
  </picture>
</p>

There are also one-click restore points, instant VM clones, a tray mode and a command line; see the [changelog](./CHANGELOG.md) for more.

## Quick Start

Reims-Go requires 64-bit Windows 10 or 11 with virtualization enabled in BIOS, a Vulkan-capable discrete GPU (NVIDIA RTX recommended), at least 16 GB of RAM, and at least 150 GB of free disk space outside the system drive.

Download the executable from [Releases](https://github.com/Nwflower/Reims-Go/releases/latest) and double-click it.

1. Pick a data folder, check your PC, and install the runtime on first launch; if Windows virtualization is off, turn it on in one click and restart Windows.
2. Click **+** in the sidebar and choose **Offline installer** as the source.
3. Start the VM, click the keyboard icon in Recovery Terminal to start installing, and click **Exit recovery mode** once Setup Assistant appears.
4. Click **Install…** on the Guest Tools row of the VM page, then run the displayed command in macOS Terminal.

<details>
<summary>Command line</summary>

```powershell
reims-go doctor | Out-Host                    # Check your PC
reims-go runtime fetch | Out-Host             # Install the runtime
reims-go installer download tahoe | Out-Host  # Download an installer
reims-go vm create macos-tahoe | Out-Host     # Create a VM
reims-go vm start macos-tahoe | Out-Host      # Start the VM
```

`| Out-Host` (or `| more` in cmd) makes the terminal wait for the command to finish; `reims-go help` lists every subcommand.

</details>

<details>
<summary>Build from source</summary>

With Go 1.26+, Node.js 22, pnpm 10 and the [Wails CLI](https://wails.io/docs/gettingstarted/installation) v2.17.1, run `wails build` in the repository root; the binary is written to `build\bin\reims-go.exe`. The runtime is built separately by the [Reims vGPU fork](https://github.com/reims-go/reims-vgpu).

On Apple silicon, the experimental client uses the standalone Nivfold runner instead of the Windows QEMU runtime. Run `sh build.sh` in a separate `nivfold` checkout first. Building the runner requires Xcode with Swift 6, and running it requires macOS 13 or later. The example assumes sibling checkouts; omit `--runtime` to build only the client.

```sh
node scripts/build-macos.mjs --runtime ../nivfold/.debug/runs/nivfold/nivfold
.debug/runs/macos-client/reims-go doctor
.debug/runs/macos-client/reims-go
```

In New VM, download the compatible macOS restore image offered by Apple for the current host, or choose an existing local `.ipsw`. The Images page can also download and manage cached images. Transfer only starts when you click Download, and downloaded images can be reused. Creation installs macOS onto a new virtual disk. When it finishes, start the VM and complete Setup Assistant manually in the separate guest window. CLI creation takes the absolute path to a local restore image:

```sh
client=.debug/runs/macos-client/reims-go
"$client" vm create --ipsw /absolute/path/to/Restore.ipsw mac-test
"$client" vm list
"$client" vm start mac-test
"$client" vm stop mac-test
```

The native backend cannot open Windows x86-64 VMs or their snapshots. This experimental build does not support snapshots, suspend, restore points, shared folders, or Reims vGPU.

</details>

## FAQ

<details>
<summary><b>Is it legal to run macOS on a non-Apple PC?</b></summary>
<br>

The macOS license only permits virtualization on Apple hardware; do not use it beyond personal study and research. Reims-Go distributes no Apple files, and installers are downloaded directly from Apple by your own machine.

</details>

<details>
<summary><b>Does it work with AMD GPUs or integrated graphics?</b></summary>
<br>

Not yet verified. If acceleration fails, switch graphics to VMware SVGA in the VM settings to boot without GPU acceleration.

</details>

<details>
<summary><b>Windows blocked the exe. What now?</b></summary>
<br>

The exe isn't code-signed yet. Click **More info** → **Run anyway**, or verify it against `SHA256SUMS.txt` from Releases.

</details>

<details>
<summary><b>Does it need admin rights or upload my data?</b></summary>
<br>

Admin approval is only needed to turn on WHPX. The app only talks to Apple, GitHub and the plugin market, and collects no usage statistics.

</details>

<details>
<summary><b>How do I uninstall it?</b></summary>
<br>

Quit from the tray, then delete the exe and the data folder you chose.

</details>

## Plugins

Install themes, language packs, VM templates and more from the app's **Plugins** page, or browse them on the [website](https://reims.dev/en/plugins); if a plugin breaks startup, launch with `reims-go --safe-mode` to skip it. To write plugins, see [`pkg/pluginproto`](./pkg/pluginproto).

## Community

- Join the [Discord server](https://discord.gg/Tj682rW5rS) for English and Chinese discussion, troubleshooting, and hardware reports.
- Join QQ Group [1136042744](https://qm.qq.com/q/TBmRJlVbSo) for Chinese community chat.
- Browse the [`reims-go`](https://github.com/reims-go) GitHub organization for the official plugin market.

Report bugs in [Issues](https://github.com/Nwflower/Reims-Go/issues) with the output of `reims-go doctor`.

## License and Acknowledgements

Reims-Go is licensed under [Apache-2.0](./LICENSE) and provided "as is". Runtime component licenses are listed in [`NOTICE.md`](./NOTICE.md). Thanks to [reims-vgpu](https://github.com/steelbrain/reims-vgpu), [QEMU](https://www.qemu.org/), [OpenCore](https://github.com/acidanthera/OpenCorePkg), and [Wails](https://wails.io/).

Community link to [LINUX DO](https://linux.do/).

## Star History

<a href="https://www.star-history.com/#Nwflower/Reims-Go&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=Nwflower/Reims-Go&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=Nwflower/Reims-Go&type=Date" />
    <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=Nwflower/Reims-Go&type=Date" />
  </picture>
</a>

<br />

<p align="center"><sub>Reims-Go is not affiliated with Apple Inc. or the upstream reims-vgpu project. macOS is a registered trademark of Apple Inc.</sub></p>
